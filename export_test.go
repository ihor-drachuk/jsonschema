package jsonschema

// PatternSize is patternSize for the tests.
type PatternSize = patternSize

// PatternSizeOf returns the memory of the patterns of the call that compiled
// sch, by kind.
func PatternSizeOf(sch *Schema) PatternSize {
	if sch.patternSize == nil {
		return PatternSize{}
	}
	return *sch.patternSize
}

// LimitsOf returns the limits that e reports.
func LimitsOf(e *PatternLimitError) PatternLimits {
	return e.limits
}

// CompilePattern compiles pattern as CompileBudget compiles the pattern of a
// schema with no pattern limits, charging m.
func CompilePattern(pattern string, m *Meter) error {
	var err error
	if berr := m.run(func() {
		run := &patternRun{compiled: map[string]compiledPattern{}}
		_, err = (&patterns{}).compile(pattern, &m.steps, run)
	}); berr != nil {
		return berr
	}
	return err
}
