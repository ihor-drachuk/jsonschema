package jsonschema

import (
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/santhosh-tekuri/jsonschema/v6/internal/steps"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"golang.org/x/text/message"
)

func (sch *Schema) Validate(v any) error {
	return sch.validate(v, nil, nil, nil, false, nil, runOpts{})
}

// ValidateMax is like Validate, but every schema stops collecting errors once it
// has maxErrors of them, so that an invalid value with many errors costs less.
// The limit applies to each list of causes in the error tree, not to the total.
// The verdict is the same as Validate's. maxErrors <= 0 means no limit.
func (sch *Schema) ValidateMax(v any, maxErrors int) error {
	return sch.validate(v, nil, nil, nil, false, nil, runOpts{maxErrors: max(maxErrors, 0)})
}

// runOpts are the settings of a validation that the validations it starts
// for propertyNames and contentSchema take over.
type runOpts struct {
	boolResult    bool
	maxErrors     int
	meter         *steps.Meter
	limit         *errorLimit
	outerLocation []string // instance location of the value whose propertyNames or contentSchema started the run
}

// runOpts returns the settings for a validation that propertyNames or
// contentSchema starts on the value of vd.
func (vd *validator) runOpts() runOpts {
	return runOpts{boolResult: vd.boolResult, maxErrors: vd.maxErrors, meter: vd.meter, limit: vd.limit, outerLocation: vd.reportLocation()}
}

// reportLocation returns the instance location to report for a string that
// vd finds over the pattern limits: the location in the value of the
// entry point, which a run started by propertyNames or contentSchema does
// not have.
func (vd *validator) reportLocation() []string {
	if vd.outerLocation != nil {
		return vd.outerLocation
	}
	return vd.vloc
}

func (sch *Schema) validate(v any, metaRegex *regexChecker, meta *Schema, resources map[jsonPointer]*resource, assertVocabs bool, vocabularies map[string]*Vocabulary, run runOpts) error {
	run.meter.Charge(rootSteps)
	vd := validator{
		v:             v,
		vloc:          make([]string, 0, 8),
		sch:           sch,
		scp:           &scope{sch, "", 0, nil},
		ss:            &scopeStack{s: make([]scope, 0, 8)},
		ev:            newEvalState(v, sch),
		errors:        nil,
		boolErr:       &ValidationError{},
		boolResult:    run.boolResult,
		maxErrors:     run.maxErrors,
		meter:         run.meter,
		limit:         run.limit,
		outerLocation: run.outerLocation,
		metaRegex:     metaRegex,
		meta:          meta,
		resources:     resources,
		assertVocabs:  assertVocabs,
		vocabularies:  vocabularies,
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
	v             any
	vloc          []string
	sch           *Schema
	scp           *scope
	ss            *scopeStack
	ev            *evalState // nil when no unevaluated* keyword needs annotations of v
	errors        []*ValidationError
	boolErr       *ValidationError // returned by failed checks of boolean mode, one per validation
	boolResult    bool             // is interested to know valid or not (but not actuall error)
	maxErrors     int              // errors kept in errors and in each list of causes; 0 = no limit
	meter         *steps.Meter     // step budget of the whole validation; nil: no budget
	limit         *errorLimit      // leaf errors of the whole validation; nil: no limit
	outerLocation []string         // see runOpts.outerLocation; nil at an entry point
	metaRegex     *regexChecker    // format regex of a schema checked against its metaschema; nil for values

	// meta validation
	meta         *Schema                   // set only when validating with metaschema
	resources    map[jsonPointer]*resource // resources which should be validated with their dialect
	assertVocabs bool
	vocabularies map[string]*Vocabulary
}

func (vd *validator) validate() error {
	vd.meter.Charge(visitSteps)
	if len(vd.vloc) > 10000 {
		return vd.fail(&kind.DepthLimit{})
	}
	s := vd.sch
	v := vd.v

	// boolean --
	if s.Bool != nil {
		if *s.Bool {
			return nil
		} else {
			return vd.fail(&kind.FalseSchema{})
		}
	}

	if vd.ev != nil {
		vd.ev.applyStatic(v, s)
	}

	// check cycle --
	scp, walked := vd.scp.checkCycle()
	vd.meter.Charge(int64(walked))
	if scp != nil {
		if vd.boolResult {
			// boolean mode drops the error kind, so we don't build its locations
			return vd.boolErr
		}
		// kwLoc runs a Sprintf per scope of the chain, and each copies the
		// location built so far, so we charge the depth times the length.
		depth := int64(vd.scp.depth())
		vd.meter.Charge(visitSteps * depth)
		loc1, loc2 := vd.scp.kwLoc(), scp.kwLoc()
		vd.meter.Charge(int64(len(loc1)+len(loc2)) * depth / 64)
		return vd.fail(&kind.RefCycle{
			URL:              s.Location,
			KeywordLocation1: loc1,
			KeywordLocation2: loc2,
		})
	}

	t := typeOf(v)
	if t == invalidType {
		return vd.fail(&kind.InvalidJsonValue{Value: v})
	}

	// type --
	if s.Types != nil && !s.Types.IsEmpty() {
		matched := s.Types.contains(t)
		if !matched && s.Types.contains(integerType) && t == numberType {
			vd.meter.Charge(numberSteps(v))
			matched = isInteger(v)
		}
		if !matched {
			if vd.boolResult {
				// boolean mode drops the error kind, so we don't build it
				return vd.boolErr
			}
			return vd.fail(&kind.Type{Got: t.String(), Want: s.Types.ToStrings()})
		}
	}

	// const --
	if s.Const != nil {
		ok, k := equals(v, *s.Const, vd.meter)
		if k != nil {
			return vd.fail(k)
		} else if !ok {
			if vd.boolResult {
				return vd.boolErr
			}
			return vd.fail(&kind.Const{Got: v, Want: *s.Const})
		}
	}

	// enum --
	if s.Enum != nil {
		matched := s.Enum.types.contains(typeOf(v))
		if matched {
			matched = false
			for _, item := range s.Enum.candidates(v, vd.meter) {
				ok, k := equals(v, item, vd.meter)
				if k != nil {
					return vd.fail(k)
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
			return vd.fail(&kind.Enum{Got: v, Want: s.Enum.Values})
		}
	}

	// format --
	if s.Format != nil {
		vd.meter.Charge(formatSteps(v))
		var err error
		if rc := vd.regexChecker(s); rc != nil {
			err = rc.check(v, vd.meter, vd.reportLocation())
		} else {
			err = s.Format.Validate(v)
		}
		if err != nil {
			return vd.fail(&kind.Format{Got: v, Want: s.Format.Name, Err: err})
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
		vd.meter.Charge(1)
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
		vd.meter.Charge(memberSteps + int64(len(s.PatternProperties)))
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
			if vd.matchString(regex, pname) {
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
			vd.meter.Charge(memberSteps)
			if vd.stop() {
				return
			}
			sch, meta, resources := s.PropertyNames, vd.meta, vd.resources
			res := vd.metaResource(sch)
			if res != nil {
				meta = res.dialect.getSchema(vd.assertVocabs, vd.vocabularies)
				sch = meta
			}
			if err := sch.validate(pname, vd.metaRegex, meta, resources, vd.assertVocabs, vd.vocabularies, vd.runOpts()); err != nil {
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
		vd.meter.Charge(1)
		if vd.stop() {
			return
		}
		if _, ok := obj[pname]; ok {
			vd.addErr(vd.validateSelf(sch, "", false))
		}
	}

	// dependentRequired --
	for pname, reqd := range s.DependentRequired {
		vd.meter.Charge(1)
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
		i, j, k := duplicates(arr, vd.meter)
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
		vd.meter.Charge(bytesSteps(len(str)))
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
		if !vd.matchString(s.Pattern, str) {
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
		vd.meter.Charge(encodingSteps(len(str)))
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
		vd.meter.Charge(contentSteps(len(decoded)))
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
		if err = sch.validate(*deserialized, vd.metaRegex, meta, resources, vd.assertVocabs, vd.vocabularies, vd.runOpts()); err != nil {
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
	vd.meter.Charge(numberSteps(v))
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
			if vd.meter == nil {
				gotRat = num.rat()
			} else {
				vd.meter.Charge(num.roundedRatSteps())
				gotRat = num.roundedRat()
			}
		}
		return gotRat
	}

	cmpBound := func(bound *big.Rat, bd decBound) int {
		vd.meter.Charge(num.cmpBoundSteps(bound, bd))
		return num.cmpBound(bound, bd)
	}

	// minimum --
	if s.Minimum != nil && cmpBound(s.Minimum, s.minD) < 0 {
		vd.addError(&kind.Minimum{Got: got(), Want: s.Minimum})
	}

	// maximum --
	if s.Maximum != nil && cmpBound(s.Maximum, s.maxD) > 0 {
		vd.addError(&kind.Maximum{Got: got(), Want: s.Maximum})
	}

	// exclusiveMinimum
	if s.ExclusiveMinimum != nil && cmpBound(s.ExclusiveMinimum, s.exMinD) <= 0 {
		vd.addError(&kind.ExclusiveMinimum{Got: got(), Want: s.ExclusiveMinimum})
	}

	// exclusiveMaximum
	if s.ExclusiveMaximum != nil && cmpBound(s.ExclusiveMaximum, s.exMaxD) >= 0 {
		vd.addError(&kind.ExclusiveMaximum{Got: got(), Want: s.ExclusiveMaximum})
	}

	// multipleOf
	if s.MultipleOf != nil {
		vd.meter.Charge(num.multipleOfSteps(s.MultipleOf))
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
				vd.meter.Charge(memberSteps)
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
				vd.meter.Charge(1)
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
	vd.meter.Charge(int64(vd.scp.depth()))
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
		v:             vd.v,
		vloc:          vd.vloc,
		sch:           sch,
		scp:           scp,
		ss:            vd.ss,
		errors:        nil,
		boolResult:    vd.boolResult || boolResult,
		maxErrors:     vd.maxErrors,
		meter:         vd.meter,
		limit:         vd.limit,
		boolErr:       vd.boolErr,
		outerLocation: vd.outerLocation,
		metaRegex:     vd.metaRegex,
		meta:          vd.meta,
		resources:     vd.resources,
		assertVocabs:  vd.assertVocabs,
		vocabularies:  vd.vocabularies,
	}
	subvd.handleMeta()
	switch {
	case needsOwnState(vd.v, subvd.sch):
		// its unevaluated* keyword sees only the annotations of its own subtree
		subvd.ev = newEvalState(vd.v, subvd.sch)
		err := subvd.validate()
		if err == nil && !vd.ev.done(vd.v) {
			vd.meter.Charge(int64(len(subvd.ev.propLog) + len(subvd.ev.itemLog)))
			vd.ev.merge(subvd.ev, vd.v)
		}
		return err
	case !vd.ev.done(vd.v):
		subvd.ev = vd.ev
		mark := vd.ev.mark()
		err := subvd.validate()
		if err != nil {
			vd.meter.Charge(vd.ev.logSince(mark))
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
		vd.meter.Charge(int64(len(vd.vloc)))
		vd.vloc = slices.Grow(vd.vloc, len(vd.vloc)+len(tokens))
	}
	return append(vd.vloc, tokens...)
}

func (vd *validator) validateVal(sch *Schema, v any, vtok string, boolResult bool) error {
	vloc := vd.childLoc(vtok)
	scp := vd.ss.push(scope{sch, "", vd.scp.vid + 1, vd.scp})
	defer vd.ss.pop()
	subvd := validator{
		v:             v,
		vloc:          vloc,
		sch:           sch,
		scp:           scp,
		ss:            vd.ss,
		errors:        nil,
		boolResult:    vd.boolResult || boolResult,
		maxErrors:     vd.maxErrors,
		meter:         vd.meter,
		limit:         vd.limit,
		boolErr:       vd.boolErr,
		outerLocation: vd.outerLocation,
		metaRegex:     vd.metaRegex,
		meta:          vd.meta,
		resources:     vd.resources,
		assertVocabs:  vd.assertVocabs,
		vocabularies:  vd.vocabularies,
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
		v:             v,
		vloc:          vloc,
		sch:           sch,
		scp:           scp,
		ss:            vd.ss,
		errors:        nil,
		boolResult:    vd.boolResult,
		maxErrors:     vd.maxErrors,
		meter:         vd.meter,
		limit:         vd.limit,
		boolErr:       vd.boolErr,
		outerLocation: vd.outerLocation,
		metaRegex:     vd.metaRegex,
		meta:          vd.meta,
		resources:     vd.resources,
		assertVocabs:  vd.assertVocabs,
		vocabularies:  vd.vocabularies,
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
	// escaping copies every byte of every token
	ptrBytes := len(vd.vloc)
	for _, tok := range vd.vloc {
		ptrBytes += len(tok)
	}
	vd.meter.Charge(int64(ptrBytes)/8 + 1)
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
		vd.meter.Charge(1)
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
		vd.meter.Charge(1)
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

// regexChecker returns the check of the format regex of s, or nil when the
// format of s is another one: the check of the metaschema when a schema is
// checked, otherwise the one that s was compiled with.
func (vd *validator) regexChecker(s *Schema) *regexChecker {
	if s.Format.Name != "regex" {
		return nil
	}
	if vd.metaRegex != nil {
		return vd.metaRegex
	}
	return s.regexFormat
}

// error helpers --

func (vd *validator) instanceLocation() []string {
	vd.meter.Charge(int64(len(vd.vloc)))
	return slices.Clone(vd.vloc)
}

func (vd *validator) error(kind ErrorKind) *ValidationError {
	if vd.boolResult {
		return vd.boolErr
	}
	vd.meter.Charge(visitSteps)
	return &ValidationError{
		SchemaURL:        vd.sch.Location,
		InstanceLocation: vd.instanceLocation(),
		ErrorKind:        kind,
		Causes:           nil,
	}
}

// stop reports whether the remaining keywords cannot change the result: in
// boolean mode the first error decides it, and with maxErrors the list is full.
// After ValidateLimits left an error out, detailed validators stop too,
// because no error they find would be kept.
func (vd *validator) stop() bool {
	if vd.limit.isTruncated() && !vd.boolResult {
		return true
	}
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
	if vd.full(vd.errors) {
		return
	}
	if verr := vd.leaf(kind); verr != nil {
		vd.errors = append(vd.errors, verr)
	}
}

func (vd *validator) addErrors(errors []*ValidationError, kind ErrorKind) {
	if vd.full(vd.errors) {
		return
	}
	if len(errors) == 0 {
		// A node without causes is a leaf of the error tree, so we count it in
		// the limits of ValidateLimits as addError does.
		if verr := vd.leaf(kind); verr != nil {
			if verr != vd.boolErr {
				verr.Causes = errors
			}
			vd.errors = append(vd.errors, verr)
		}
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
	vd.meter.Charge(int64(len(reqd)))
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

// checkCycle returns the scope that validates the same value with the same
// schema, if any, and the number of scopes it walked.
func (sc *scope) checkCycle() (*scope, int) {
	walked := 0
	scp := sc.parent
	for scp != nil {
		walked++
		if scp.vid != sc.vid {
			break
		}
		if scp.sch == sc.sch {
			return scp, walked
		}
		scp = scp.parent
	}
	return nil, walked
}

// depth returns the length of the scope chain.
func (sc *scope) depth() int {
	n := 0
	for ; sc != nil; sc = sc.parent {
		n++
	}
	return n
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

// logSince returns the number of annotations added after m.
func (e *evalState) logSince(m evalMark) int64 {
	return int64(len(e.propLog) - m.nProps + len(e.itemLog) - m.nItems)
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
