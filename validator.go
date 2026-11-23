package jsonschema

import (
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"golang.org/x/text/message"
)

func (sch *Schema) Validate(v any) error {
	return sch.validate(v, nil, nil, nil, false, nil, 0)
}

// ValidateMax is like Validate, but every schema stops collecting errors once it
// has maxErrors of them, so that an invalid value with many errors costs less.
// The limit applies to each list of causes in the error tree, not to the total.
// The verdict is the same as Validate's. maxErrors <= 0 means no limit.
func (sch *Schema) ValidateMax(v any, maxErrors int) error {
	return sch.validate(v, nil, nil, nil, false, nil, max(maxErrors, 0))
}

func (sch *Schema) validate(v any, regexpEngine RegexpEngine, meta *Schema, resources map[jsonPointer]*resource, assertVocabs bool, vocabularies map[string]*Vocabulary, maxErrors int) error {
	vd := validator{
		v:            v,
		vloc:         make([]string, 0, 8),
		sch:          sch,
		scp:          &scope{sch, "", 0, nil},
		ss:           &scopeStack{s: make([]scope, 0, 8)},
		ev:           newEvalState(v, sch),
		errors:       nil,
		boolErr:      &ValidationError{},
		boolResult:   false,
		maxErrors:    maxErrors,
		regexpEngine: regexpEngine,
		meta:         meta,
		resources:    resources,
		assertVocabs: assertVocabs,
		vocabularies: vocabularies,
	}
	if err := vd.validate(); err != nil {
		verr := err.(*ValidationError)
		var causes []*ValidationError
		if _, ok := verr.ErrorKind.(*kind.Group); ok {
			causes = verr.Causes
		} else {
			causes = []*ValidationError{verr}
		}
		return &ValidationError{
			SchemaURL:        sch.Location,
			InstanceLocation: nil,
			ErrorKind:        &kind.Schema{Location: sch.Location},
			Causes:           causes,
		}
	}

	return nil
}

type validator struct {
	v            any
	vloc         []string
	sch          *Schema
	scp          *scope
	ss           *scopeStack
	ev           *evalState // nil when no unevaluated* keyword needs annotations of v
	errors       []*ValidationError
	boolErr      *ValidationError // returned by failed checks of boolean mode, one per validation
	boolResult   bool             // is interested to know valid or not (but not actuall error)
	maxErrors    int              // errors kept in errors and in each list of causes; 0 = no limit
	regexpEngine RegexpEngine

	// meta validation
	meta         *Schema                   // set only when validating with metaschema
	resources    map[jsonPointer]*resource // resources which should be validated with their dialect
	assertVocabs bool
	vocabularies map[string]*Vocabulary
}

func (vd *validator) validate() error {
	if len(vd.vloc) > 10000 {
		return vd.error(&kind.DepthLimit{})
	}
	s := vd.sch
	v := vd.v

	// boolean --
	if s.Bool != nil {
		if *s.Bool {
			return nil
		} else {
			return vd.error(&kind.FalseSchema{})
		}
	}

	if vd.ev != nil {
		vd.ev.applyStatic(v, s)
	}

	// check cycle --
	if scp := vd.scp.checkCycle(); scp != nil {
		if vd.boolResult {
			// boolean mode drops the error kind, so we don't build its locations
			return vd.boolErr
		}
		return vd.error(&kind.RefCycle{
			URL:              s.Location,
			KeywordLocation1: vd.scp.kwLoc(),
			KeywordLocation2: scp.kwLoc(),
		})
	}

	t := typeOf(v)
	if t == invalidType {
		return vd.error(&kind.InvalidJsonValue{Value: v})
	}

	// type --
	if s.Types != nil && !s.Types.IsEmpty() {
		matched := s.Types.contains(t) || (s.Types.contains(integerType) && t == numberType && isInteger(v))
		if !matched {
			if vd.boolResult {
				// boolean mode drops the error kind, so we don't build it
				return vd.boolErr
			}
			return vd.error(&kind.Type{Got: t.String(), Want: s.Types.ToStrings()})
		}
	}

	// const --
	if s.Const != nil {
		ok, k := equals(v, *s.Const)
		if k != nil {
			return vd.error(k)
		} else if !ok {
			if vd.boolResult {
				return vd.boolErr
			}
			return vd.error(&kind.Const{Got: v, Want: *s.Const})
		}
	}

	// enum --
	if s.Enum != nil {
		matched := s.Enum.types.contains(typeOf(v))
		if matched {
			matched = false
			for _, item := range s.Enum.candidates(v) {
				ok, k := equals(v, item)
				if k != nil {
					return vd.error(k)
				} else if ok {
					matched = true
					break
				}
			}
		}
		if !matched {
			if vd.boolResult {
				return vd.boolErr
			}
			return vd.error(&kind.Enum{Got: v, Want: s.Enum.Values})
		}
	}

	// format --
	if s.Format != nil {
		var err error
		if s.Format.Name == "regex" && vd.regexpEngine != nil {
			err = vd.regexpEngine.validate(v)
		} else {
			err = s.Format.Validate(v)
		}
		if err != nil {
			return vd.error(&kind.Format{Got: v, Want: s.Format.Name, Err: err})
		}
	}

	// $ref --
	if s.Ref != nil {
		err := vd.validateRef(s.Ref, "$ref")
		if s.DraftVersion < 2019 {
			return err
		}
		if err != nil {
			vd.addErr(err)
		}
	}

	// type specific validations --
	switch v := v.(type) {
	case map[string]any:
		vd.objValidate(v)
	case []any:
		vd.arrValidate(v)
	case string:
		vd.strValidate(v)
	case json.Number, float32, float64, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		vd.numValidate(v)
	}

	if !vd.stop() {
		if s.DraftVersion >= 2019 {
			vd.validateRefs()
		}
		vd.condValidate()

		if len(s.Extensions) > 0 {
			vd.extValidate(v)
		}

		if s.DraftVersion >= 2019 && !vd.stop() {
			vd.unevalValidate()
		}
	}

	switch {
	case len(vd.errors) == 0:
		return nil
	case len(vd.errors) == 1 || vd.boolResult:
		return vd.errors[0]
	default:
		verr := vd.error(&kind.Group{})
		verr.Causes = vd.errors
		return verr
	}
}

func (vd *validator) objValidate(obj map[string]any) {
	s := vd.sch

	// minProperties --
	if s.MinProperties != nil {
		if len(obj) < *s.MinProperties {
			vd.addError(&kind.MinProperties{Got: len(obj), Want: *s.MinProperties})
		}
	}

	// maxProperties --
	if s.MaxProperties != nil {
		if len(obj) > *s.MaxProperties {
			vd.addError(&kind.MaxProperties{Got: len(obj), Want: *s.MaxProperties})
		}
	}

	// required --
	if len(s.Required) > 0 {
		if missing := vd.findMissing(obj, s.Required); missing != nil {
			vd.addError(&kind.Required{Missing: missing})
		}
	}

	if vd.stop() {
		return
	}

	// dependencies --
	for pname, dep := range s.Dependencies {
		if vd.stop() {
			return
		}
		if _, ok := obj[pname]; ok {
			switch dep := dep.(type) {
			case []string:
				if missing := vd.findMissing(obj, dep); missing != nil {
					vd.addError(&kind.Dependency{Prop: pname, Missing: missing})
				}
			case *Schema:
				vd.addErr(vd.validateSelf(dep, "", false))
			}
		}
	}

	var additionalPros []string
	for pname, pvalue := range obj {
		if vd.stop() {
			return
		}
		evaluated := false

		// properties --
		if sch, ok := s.Properties[pname]; ok {
			evaluated = true
			vd.addErr(vd.validateVal(sch, pvalue, pname, false))
		}

		// patternProperties --
		for regex, sch := range s.PatternProperties {
			if regex.MatchString(pname) {
				evaluated = true
				vd.addErr(vd.validateVal(sch, pvalue, pname, false))
			}
		}

		if !evaluated && s.AdditionalProperties != nil {
			evaluated = true
			switch additional := s.AdditionalProperties.(type) {
			case bool:
				if !additional {
					additionalPros = append(additionalPros, pname)
				}
			case *Schema:
				vd.addErr(vd.validateVal(additional, pvalue, pname, false))
			}
		}

		if evaluated && vd.ev != nil {
			vd.ev.addProp(pname)
		}
	}
	if len(additionalPros) > 0 {
		vd.addError(&kind.AdditionalProperties{Properties: additionalPros})
	}

	if s.DraftVersion == 4 {
		return
	}

	// propertyNames --
	if s.PropertyNames != nil {
		for pname := range obj {
			if vd.stop() {
				return
			}
			sch, meta, resources := s.PropertyNames, vd.meta, vd.resources
			res := vd.metaResource(sch)
			if res != nil {
				meta = res.dialect.getSchema(vd.assertVocabs, vd.vocabularies)
				sch = meta
			}
			if err := sch.validate(pname, vd.regexpEngine, meta, resources, vd.assertVocabs, vd.vocabularies, vd.maxErrors); err != nil {
				verr := err.(*ValidationError)
				verr.InstanceLocation = vd.instanceLocation()
				verr.SchemaURL = s.PropertyNames.Location
				verr.ErrorKind = &kind.PropertyNames{Property: pname}
				vd.addErr(verr)
			}
		}
	}

	if s.DraftVersion == 6 {
		return
	}

	// dependentSchemas --
	for pname, sch := range s.DependentSchemas {
		if vd.stop() {
			return
		}
		if _, ok := obj[pname]; ok {
			vd.addErr(vd.validateSelf(sch, "", false))
		}
	}

	// dependentRequired --
	for pname, reqd := range s.DependentRequired {
		if vd.stop() {
			return
		}
		if _, ok := obj[pname]; ok {
			if missing := vd.findMissing(obj, reqd); missing != nil {
				vd.addError(&kind.DependentRequired{Prop: pname, Missing: missing})
			}
		}
	}
}

func (vd *validator) arrValidate(arr []any) {
	s := vd.sch

	// minItems --
	if s.MinItems != nil {
		if len(arr) < *s.MinItems {
			vd.addError(&kind.MinItems{Got: len(arr), Want: *s.MinItems})
		}
	}

	// maxItems --
	if s.MaxItems != nil {
		if len(arr) > *s.MaxItems {
			vd.addError(&kind.MaxItems{Got: len(arr), Want: *s.MaxItems})
		}
	}

	// uniqueItems --
	if s.UniqueItems && len(arr) > 1 {
		i, j, k := duplicates(arr)
		if k != nil {
			vd.addError(k)
		} else if i != -1 {
			vd.addError(&kind.UniqueItems{Duplicates: [2]int{i, j}})
		}
	}

	if s.DraftVersion < 2020 {
		evaluated := 0

		// items --
		switch items := s.Items.(type) {
		case *Schema:
			for i, item := range arr {
				if vd.stop() {
					return
				}
				vd.addErr(vd.validateVal(items, item, strconv.Itoa(i), false))
			}
			evaluated = len(arr)
		case []*Schema:
			min := minInt(len(arr), len(items))
			for i, item := range arr[:min] {
				if vd.stop() {
					return
				}
				vd.addErr(vd.validateVal(items[i], item, strconv.Itoa(i), false))
			}
			evaluated = min
		}

		// additionalItems --
		if s.AdditionalItems != nil {
			switch additional := s.AdditionalItems.(type) {
			case bool:
				if !additional && evaluated != len(arr) {
					vd.addError(&kind.AdditionalItems{Count: len(arr) - evaluated})
				}
			case *Schema:
				for i, item := range arr[evaluated:] {
					if vd.stop() {
						return
					}
					vd.addErr(vd.validateVal(additional, item, strconv.Itoa(evaluated+i), false))
				}
			}
		}
	} else {
		evaluated := minInt(len(s.PrefixItems), len(arr))

		// prefixItems --
		for i, item := range arr[:evaluated] {
			if vd.stop() {
				return
			}
			vd.addErr(vd.validateVal(s.PrefixItems[i], item, strconv.Itoa(i), false))
		}

		// items2020 --
		if s.Items2020 != nil {
			for i, item := range arr[evaluated:] {
				if vd.stop() {
					return
				}
				vd.addErr(vd.validateVal(s.Items2020, item, strconv.Itoa(evaluated+i), false))
			}
		}
	}

	// contains --
	if s.Contains != nil && !vd.stop() {
		var matched []int

		// verdicts first, and errors of the failed items only when contains
		// fails
		for i, item := range arr {
			if vd.validateVal(s.Contains, item, strconv.Itoa(i), true) == nil {
				matched = append(matched, i)
				if s.DraftVersion >= 2020 && vd.ev != nil {
					vd.ev.addItem(i)
				}
			}
		}
		failedItems := func() []*ValidationError {
			if vd.boolResult {
				return nil
			}
			var errors []*ValidationError
			next := 0 // index into matched, which is ascending
			for i, item := range arr {
				if vd.full(errors) {
					break
				}
				if next < len(matched) && matched[next] == i {
					next++
					continue
				}
				if err := vd.validateVal(s.Contains, item, strconv.Itoa(i), false); err != nil {
					errors = append(errors, err.(*ValidationError))
				}
			}
			return errors
		}

		// minContains --
		if s.MinContains != nil {
			if len(matched) < *s.MinContains {
				vd.addErrors(failedItems(), &kind.MinContains{Got: matched, Want: *s.MinContains})
			}
		} else if len(matched) == 0 {
			vd.addErrors(failedItems(), &kind.Contains{})
		}

		// maxContains --
		if s.MaxContains != nil {
			if len(matched) > *s.MaxContains {
				vd.addError(&kind.MaxContains{Got: matched, Want: *s.MaxContains})
			}
		}
	}
}

func (vd *validator) strValidate(str string) {
	s := vd.sch

	strLen := -1
	if s.MinLength != nil || s.MaxLength != nil {
		strLen = utf8.RuneCount([]byte(str))
	}

	// minLength --
	if s.MinLength != nil {
		if strLen < *s.MinLength {
			vd.addError(&kind.MinLength{Got: strLen, Want: *s.MinLength})
		}
	}

	// maxLength --
	if s.MaxLength != nil {
		if strLen > *s.MaxLength {
			vd.addError(&kind.MaxLength{Got: strLen, Want: *s.MaxLength})
		}
	}

	// pattern --
	if s.Pattern != nil {
		if !s.Pattern.MatchString(str) {
			vd.addError(&kind.Pattern{Got: str, Want: s.Pattern.String()})
		}
	}

	if s.DraftVersion == 6 {
		return
	}

	var err error

	// contentEncoding --
	var decoded []byte
	var decodeErr error = nil
	if s.ContentEncoding != nil {
		decoded, decodeErr = s.ContentEncoding.Decode(str)
		if decodeErr != nil {
			vd.addError(&kind.ContentEncoding{Want: s.ContentEncoding.Name, Err: decodeErr})
		}
	}

	var deserialized *any
	if decodeErr == nil && s.ContentMediaType != nil {
		if decoded == nil {
			decoded = []byte(str)
		}
		if s.ContentSchema == nil {
			err = s.ContentMediaType.Validate(decoded)
		} else {
			var value any
			value, err = s.ContentMediaType.UnmarshalJSON(decoded)
			if err == nil {
				deserialized = &value
			}
		}
		if err != nil {
			vd.addError(&kind.ContentMediaType{
				Got:  decoded,
				Want: s.ContentMediaType.Name,
				Err:  err,
			})
		}
	}

	if deserialized != nil && s.ContentSchema != nil {
		sch, meta, resources := s.ContentSchema, vd.meta, vd.resources
		res := vd.metaResource(sch)
		if res != nil {
			meta = res.dialect.getSchema(vd.assertVocabs, vd.vocabularies)
			sch = meta
		}
		if err = sch.validate(*deserialized, vd.regexpEngine, meta, resources, vd.assertVocabs, vd.vocabularies, vd.maxErrors); err != nil {
			verr := err.(*ValidationError)
			verr.InstanceLocation = vd.instanceLocation()
			verr.SchemaURL = s.Location
			verr.ErrorKind = &kind.ContentSchema{}
			vd.addErr(verr)
		}
	}
}

func (vd *validator) numValidate(v any) {
	s := vd.sch

	if s.Minimum == nil && s.Maximum == nil &&
		s.ExclusiveMinimum == nil && s.ExclusiveMaximum == nil &&
		s.MultipleOf == nil {
		return
	}
	num, ok := parseNumber(v)
	if !ok {
		vd.addError(&kind.LargeNumber{Value: v})
		return
	}
	var gotRat *big.Rat
	got := func() *big.Rat {
		// We build the value only in detailed mode, because the exact value of
		// 1e999999 takes ~15 ms, and boolean mode drops error kinds.
		if gotRat == nil && !vd.boolResult {
			gotRat = num.rat()
		}
		return gotRat
	}

	// minimum --
	if s.Minimum != nil && num.cmpBound(s.Minimum, s.minD) < 0 {
		vd.addError(&kind.Minimum{Got: got(), Want: s.Minimum})
	}

	// maximum --
	if s.Maximum != nil && num.cmpBound(s.Maximum, s.maxD) > 0 {
		vd.addError(&kind.Maximum{Got: got(), Want: s.Maximum})
	}

	// exclusiveMinimum
	if s.ExclusiveMinimum != nil && num.cmpBound(s.ExclusiveMinimum, s.exMinD) <= 0 {
		vd.addError(&kind.ExclusiveMinimum{Got: got(), Want: s.ExclusiveMinimum})
	}

	// exclusiveMaximum
	if s.ExclusiveMaximum != nil && num.cmpBound(s.ExclusiveMaximum, s.exMaxD) >= 0 {
		vd.addError(&kind.ExclusiveMaximum{Got: got(), Want: s.ExclusiveMaximum})
	}

	// multipleOf
	if s.MultipleOf != nil {
		if !num.multipleOf(s.MultipleOf) {
			vd.addError(&kind.MultipleOf{Got: got(), Want: s.MultipleOf})
		}
	}
}

func (vd *validator) condValidate() {
	s := vd.sch

	// not --
	if s.Not != nil {
		if vd.validateSelf(s.Not, "", true) == nil {
			vd.addError(&kind.Not{})
		}
	}

	// allOf --
	if len(s.AllOf) > 0 && !vd.stop() {
		var errors []*ValidationError
		for _, sch := range s.AllOf {
			if err := vd.validateSelf(sch, "", false); err != nil {
				errors = append(errors, err.(*ValidationError))
				if vd.boolResult || vd.full(errors) {
					break
				}
			}
		}
		if len(errors) != 0 {
			vd.addErrors(errors, &kind.AllOf{})
		}
	}

	// anyOf, oneOf: branches first run for a verdict only, and the errors of
	// failed branches are built only when the keyword fails
	branchErrors := func(schemas []*Schema) []*ValidationError {
		if vd.boolResult {
			return nil
		}
		var errors []*ValidationError
		for _, sch := range schemas {
			if vd.full(errors) {
				break
			}
			if err := vd.validateSelf(sch, "", false); err != nil {
				errors = append(errors, err.(*ValidationError))
			}
		}
		return errors
	}

	// anyOf
	if len(s.AnyOf) > 0 && !vd.stop() {
		var matched bool
		for _, sch := range s.AnyOf {
			if vd.validateSelf(sch, "", true) == nil {
				matched = true
				// for uneval, all schemas must be evaluated
				if vd.ev.done(vd.v) {
					break
				}
			}
		}
		if !matched {
			vd.addErrors(branchErrors(s.AnyOf), &kind.AnyOf{})
		}
	}

	// oneOf
	if len(s.OneOf) > 0 && !vd.stop() {
		var matched = -1
		for i, sch := range s.OneOf {
			if vd.validateSelf(sch, "", true) == nil {
				if matched == -1 {
					matched = i
				} else {
					vd.addError(&kind.OneOf{Subschemas: []int{matched, i}})
					break
				}
			}
		}
		if matched == -1 {
			vd.addErrors(branchErrors(s.OneOf), &kind.OneOf{Subschemas: nil})
		}
	}

	// if, then, else --
	if s.If != nil && !vd.stop() {
		if vd.validateSelf(s.If, "", true) == nil {
			if s.Then != nil {
				vd.addErr(vd.validateSelf(s.Then, "", false))
			}
		} else if s.Else != nil {
			vd.addErr(vd.validateSelf(s.Else, "", false))
		}
	}
}

func (vd *validator) unevalValidate() {
	s := vd.sch

	// unevaluatedProperties
	if obj, ok := vd.v.(map[string]any); ok && s.UnevaluatedProperties != nil {
		if ev := vd.ev; !ev.allProps {
			for pname, pvalue := range obj {
				if vd.stop() {
					return
				}
				if _, done := ev.props[pname]; !done {
					vd.addErr(vd.validateVal(s.UnevaluatedProperties, pvalue, pname, false))
				}
			}
			ev.allProps = true
		}
	}

	// unevaluatedItems
	if arr, ok := vd.v.([]any); ok && s.UnevaluatedItems != nil {
		if ev := vd.ev; !ev.allItems {
			for i := ev.prefix; i < len(arr); i++ {
				if vd.stop() {
					return
				}
				if _, done := ev.items[i]; !done {
					vd.addErr(vd.validateVal(s.UnevaluatedItems, arr[i], strconv.Itoa(i), false))
				}
			}
			ev.allItems = true
		}
	}
}

// extValidate runs the extensions on a heap copy of vd, because an extension
// may keep its ValidatorContext, and a context of vd itself would move every
// validator to the heap.
func (vd *validator) extValidate(v any) {
	cp := new(validator)
	*cp = *vd
	cp.scp = heapScope(vd.scp)
	cp.ss = &scopeStack{}
	for _, ext := range vd.sch.Extensions {
		ext.Validate(&ValidatorContext{cp}, v)
	}
	vd.errors = cp.errors
}

// validation helpers --

func (vd *validator) validateSelf(sch *Schema, refKw string, boolResult bool) error {
	scp := vd.ss.push(scope{sch, refKw, vd.scp.vid, vd.scp})
	defer vd.ss.pop()
	subvd := validator{
		v:            vd.v,
		vloc:         vd.vloc,
		sch:          sch,
		scp:          scp,
		ss:           vd.ss,
		errors:       nil,
		boolResult:   vd.boolResult || boolResult,
		maxErrors:    vd.maxErrors,
		boolErr:      vd.boolErr,
		regexpEngine: vd.regexpEngine,
		meta:         vd.meta,
		resources:    vd.resources,
		assertVocabs: vd.assertVocabs,
		vocabularies: vd.vocabularies,
	}
	subvd.handleMeta()
	switch {
	case needsOwnState(vd.v, subvd.sch):
		// its unevaluated* keyword sees only the annotations of its own subtree
		subvd.ev = newEvalState(vd.v, subvd.sch)
		err := subvd.validate()
		if err == nil && !vd.ev.done(vd.v) {
			vd.ev.merge(subvd.ev, vd.v)
		}
		return err
	case !vd.ev.done(vd.v):
		subvd.ev = vd.ev
		mark := vd.ev.mark()
		err := subvd.validate()
		if err != nil {
			// annotations of a failed subschema are dropped
			vd.ev.rollback(mark)
		}
		return err
	default:
		return subvd.validate()
	}
}

// childLoc returns the instance location of a value at tokens below the
// value of vd.
func (vd *validator) childLoc(tokens ...string) []string {
	if cap(vd.vloc)-len(vd.vloc) < len(tokens) {
		// We grow vd.vloc once for all children, otherwise each child appended
		// to a full vd.vloc copies it, and n items at depth d cost n*d.
		vd.vloc = slices.Grow(vd.vloc, len(vd.vloc)+len(tokens))
	}
	return append(vd.vloc, tokens...)
}

func (vd *validator) validateVal(sch *Schema, v any, vtok string, boolResult bool) error {
	vloc := vd.childLoc(vtok)
	scp := vd.ss.push(scope{sch, "", vd.scp.vid + 1, vd.scp})
	defer vd.ss.pop()
	subvd := validator{
		v:            v,
		vloc:         vloc,
		sch:          sch,
		scp:          scp,
		ss:           vd.ss,
		errors:       nil,
		boolResult:   vd.boolResult || boolResult,
		maxErrors:    vd.maxErrors,
		boolErr:      vd.boolErr,
		regexpEngine: vd.regexpEngine,
		meta:         vd.meta,
		resources:    vd.resources,
		assertVocabs: vd.assertVocabs,
		vocabularies: vd.vocabularies,
	}
	subvd.handleMeta()
	subvd.ev = newEvalState(v, subvd.sch)
	return subvd.validate()
}

func (vd *validator) validateValue(sch *Schema, v any, vpath []string) error {
	vloc := vd.childLoc(vpath...)
	scp := vd.ss.push(scope{sch, "", vd.scp.vid + 1, vd.scp})
	defer vd.ss.pop()
	subvd := validator{
		v:            v,
		vloc:         vloc,
		sch:          sch,
		scp:          scp,
		ss:           vd.ss,
		errors:       nil,
		boolResult:   vd.boolResult,
		maxErrors:    vd.maxErrors,
		boolErr:      vd.boolErr,
		regexpEngine: vd.regexpEngine,
		meta:         vd.meta,
		resources:    vd.resources,
		assertVocabs: vd.assertVocabs,
		vocabularies: vd.vocabularies,
	}
	subvd.handleMeta()
	subvd.ev = newEvalState(v, subvd.sch)
	return subvd.validate()
}

func (vd *validator) metaResource(sch *Schema) *resource {
	if sch != vd.meta {
		return nil
	}
	// a document without embedded resources has only the root one, so we
	// don't build a pointer for every value of a deep document
	if len(vd.resources) == 1 {
		if len(vd.vloc) > 0 {
			return nil
		}
		return vd.resources[""]
	}
	var ptr strings.Builder
	for _, tok := range vd.vloc {
		ptr.WriteByte('/')
		ptr.WriteString(escape(tok))
	}
	return vd.resources[jsonPointer(ptr.String())]
}

func (vd *validator) handleMeta() {
	res := vd.metaResource(vd.sch)
	if res == nil {
		return
	}
	sch := res.dialect.getSchema(vd.assertVocabs, vd.vocabularies)
	vd.meta = sch
	vd.sch = sch
}

// reference validation --

func (vd *validator) validateRef(sch *Schema, kw string) error {
	err := vd.validateSelf(sch, kw, false)
	if err != nil {
		if vd.boolResult {
			return err
		}
		refErr := vd.error(&kind.Reference{Keyword: kw, URL: sch.Location})
		verr := err.(*ValidationError)
		if _, ok := verr.ErrorKind.(*kind.Group); ok {
			refErr.Causes = verr.Causes
		} else {
			refErr.Causes = append(refErr.Causes, verr)
		}
		return refErr
	}
	return nil
}

func (vd *validator) resolveRecursiveAnchor(fallback *Schema) *Schema {
	sch := fallback
	scp := vd.scp
	for scp != nil {
		if scp.sch.resource.RecursiveAnchor {
			sch = scp.sch
		}
		scp = scp.parent
	}
	return sch
}

func (vd *validator) resolveDynamicAnchor(name string, fallback *Schema) *Schema {
	sch := fallback
	scp := vd.scp
	for scp != nil {
		if dsch, ok := scp.sch.resource.dynamicAnchors[name]; ok {
			sch = dsch
		}
		scp = scp.parent
	}
	return sch
}

func (vd *validator) validateRefs() {
	// $recursiveRef --
	if sch := vd.sch.RecursiveRef; sch != nil {
		if sch.RecursiveAnchor {
			sch = vd.resolveRecursiveAnchor(sch)
		}
		vd.addErr(vd.validateRef(sch, "$recursiveRef"))
	}

	// $dynamicRef --
	if dref := vd.sch.DynamicRef; dref != nil {
		sch := dref.Ref // initial target
		if dref.Anchor != "" {
			// $dynamicRef includes anchor
			if sch.DynamicAnchor == dref.Anchor {
				// initial target has matching $dynamicAnchor
				sch = vd.resolveDynamicAnchor(dref.Anchor, sch)
			}
		}
		vd.addErr(vd.validateRef(sch, "$dynamicRef"))
	}
}

// error helpers --

func (vd *validator) instanceLocation() []string {
	return slices.Clone(vd.vloc)
}

func (vd *validator) error(kind ErrorKind) *ValidationError {
	if vd.boolResult {
		return vd.boolErr
	}
	return &ValidationError{
		SchemaURL:        vd.sch.Location,
		InstanceLocation: vd.instanceLocation(),
		ErrorKind:        kind,
		Causes:           nil,
	}
}

// stop reports whether the remaining keywords cannot change the result: in
// boolean mode the first error decides it, and with maxErrors the list is full.
func (vd *validator) stop() bool {
	return len(vd.errors) > 0 && (vd.boolResult || vd.full(vd.errors))
}

// full reports whether errors already holds maxErrors errors.
func (vd *validator) full(errors []*ValidationError) bool {
	return vd.maxErrors > 0 && len(errors) >= vd.maxErrors
}

// addErr, addError and addErrors drop the error when the list is full: the
// errors already there keep the verdict.
func (vd *validator) addErr(err error) {
	if err != nil && !vd.full(vd.errors) {
		vd.errors = append(vd.errors, err.(*ValidationError))
	}
}

func (vd *validator) addError(kind ErrorKind) {
	if !vd.full(vd.errors) {
		vd.errors = append(vd.errors, vd.error(kind))
	}
}

func (vd *validator) addErrors(errors []*ValidationError, kind ErrorKind) {
	if vd.full(vd.errors) {
		return
	}
	if vd.full(errors) {
		errors = errors[:vd.maxErrors]
	}
	err := vd.error(kind)
	if err != vd.boolErr {
		err.Causes = errors
	}
	vd.errors = append(vd.errors, err)
}

func (vd *validator) findMissing(obj map[string]any, reqd []string) []string {
	var missing []string
	for _, pname := range reqd {
		if _, ok := obj[pname]; !ok {
			if vd.boolResult {
				return []string{} // non-nil
			}
			missing = append(missing, pname)
		}
	}
	return missing
}

// --

type scope struct {
	sch *Schema

	// if empty, compute from self.sch and self.parent.sch.
	// not empty, only when there is a jump i.e, $ref, $XXXRef
	refKeyword string

	// unique id of value being validated
	// if two scopes validate same value, they will have
	// same vid
	vid int

	parent *scope
}

// scopeStack hands out scope records in LIFO order without a heap allocation
// per record. A record stays valid until its pop: when append grows the slice,
// the records handed out stay in the old array, which is never written again.
type scopeStack struct{ s []scope }

func (st *scopeStack) push(sc scope) *scope {
	st.s = append(st.s, sc)
	return &st.s[len(st.s)-1]
}

func (st *scopeStack) pop() { st.s = st.s[:len(st.s)-1] }

// heapScope copies a scope chain to the heap, for a holder that may keep it
// after the records on the stack are popped.
func heapScope(sc *scope) *scope {
	var head, tail *scope
	for ; sc != nil; sc = sc.parent {
		n := &scope{sch: sc.sch, refKeyword: sc.refKeyword, vid: sc.vid}
		if head == nil {
			head = n
		} else {
			tail.parent = n
		}
		tail = n
	}
	return head
}

func (sc *scope) checkCycle() *scope {
	scp := sc.parent
	for scp != nil {
		if scp.vid != sc.vid {
			break
		}
		if scp.sch == sc.sch {
			return scp
		}
		scp = scp.parent
	}
	return nil
}

func (sc *scope) kwLoc() string {
	var loc string
	for sc.parent != nil {
		if sc.refKeyword != "" {
			loc = fmt.Sprintf("/%s%s", escape(sc.refKeyword), loc)
		} else {
			cur := sc.sch.Location
			parent := sc.parent.sch.Location
			loc = fmt.Sprintf("%s%s", cur[len(parent):], loc)
		}
		sc = sc.parent
	}
	return loc
}

// --

// evalState holds the evaluated properties or items of one instance value, as
// seen by the nearest schema with an unevaluated* keyword. It records only
// what was evaluated, so its cost follows the annotations, not the size of
// the value. In-place subschemas share it, and the logs let a failed
// subschema's additions be undone.
type evalState struct {
	props    map[string]struct{}
	propLog  []string
	allProps bool

	items    map[int]struct{} // evaluated indexes found by contains
	itemLog  []int
	prefix   int // indexes below prefix are evaluated
	allItems bool
}

type evalMark struct {
	nProps, nItems, prefix int
	allProps, allItems     bool
}

func needsOwnState(v any, sch *Schema) bool {
	switch v.(type) {
	case map[string]any:
		return sch.UnevaluatedProperties != nil
	case []any:
		return sch.UnevaluatedItems != nil
	}
	return false
}

// newEvalState returns nil when sch has no unevaluated* keyword for v.
func newEvalState(v any, sch *Schema) *evalState {
	if !needsOwnState(v, sch) {
		return nil
	}
	return &evalState{}
}

// done reports that no subschema can add an annotation: every property of v
// is evaluated, all items are, a prefix as long as v is, or nothing is
// tracked. Items found by contains are not counted, so it can be false
// although every item is evaluated.
func (e *evalState) done(v any) bool {
	if e == nil {
		return true
	}
	switch v := v.(type) {
	case map[string]any:
		// props holds only names of v
		return e.allProps || len(e.props) == len(v)
	case []any:
		// items found by contains are not counted, so that done stays O(1)
		return e.allItems || e.prefix >= len(v)
	}
	return true
}

func (e *evalState) mark() evalMark {
	return evalMark{len(e.propLog), len(e.itemLog), e.prefix, e.allProps, e.allItems}
}

func (e *evalState) rollback(m evalMark) {
	for _, k := range e.propLog[m.nProps:] {
		delete(e.props, k)
	}
	e.propLog = e.propLog[:m.nProps]
	for _, i := range e.itemLog[m.nItems:] {
		delete(e.items, i)
	}
	e.itemLog = e.itemLog[:m.nItems]
	e.prefix, e.allProps, e.allItems = m.prefix, m.allProps, m.allItems
}

func (e *evalState) addProp(k string) {
	if e.allProps {
		return
	}
	if _, ok := e.props[k]; ok {
		return
	}
	if e.props == nil {
		e.props = map[string]struct{}{}
	}
	e.props[k] = struct{}{}
	e.propLog = append(e.propLog, k)
}

func (e *evalState) addItem(i int) {
	if e.allItems || i < e.prefix {
		return
	}
	if _, ok := e.items[i]; ok {
		return
	}
	if e.items == nil {
		e.items = map[int]struct{}{}
	}
	e.items[i] = struct{}{}
	e.itemLog = append(e.itemLog, i)
}

// applyStatic records the annotations that the shape of s gives for v:
// additionalProperties evaluates all properties, items all items, and
// prefixItems (or an items array before draft 2020) a prefix.
func (e *evalState) applyStatic(v any, s *Schema) {
	switch v.(type) {
	case map[string]any:
		if s.allPropsEvaluated {
			e.allProps = true
		}
	case []any:
		if s.allItemsEvaluated {
			e.allItems = true
		} else if s.numItemsEvaluated > e.prefix {
			e.prefix = s.numItemsEvaluated
		}
	}
}

// merge adds the annotations of a successful subschema that had its own state.
func (e *evalState) merge(o *evalState, v any) {
	if o == nil {
		return
	}
	switch v.(type) {
	case map[string]any:
		if o.allProps {
			e.allProps = true
			return
		}
		for _, k := range o.propLog {
			e.addProp(k)
		}
	case []any:
		if o.allItems {
			e.allItems = true
			return
		}
		e.prefix = max(e.prefix, o.prefix)
		for _, i := range o.itemLog {
			e.addItem(i)
		}
	}
}

// --

type ValidationError struct {
	// absolute, dereferenced schema location.
	SchemaURL string

	// location of the JSON value within the instance being validated.
	InstanceLocation []string

	// kind of error
	ErrorKind ErrorKind

	// holds nested errors
	Causes []*ValidationError
}

type ErrorKind interface {
	KeywordPath() []string
	LocalizedString(*message.Printer) string
}
