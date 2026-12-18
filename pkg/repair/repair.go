package repair

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// RepairResult contains the outcome of deterministic JSON repair and Bubble schema validation.
type RepairResult struct {
	OK             bool           `json:"ok"`
	RepairedRaw    string         `json:"repairedRaw"`
	Data           map[string]any `json:"data,omitempty"`
	RepairsApplied []string       `json:"repairsApplied"`
	ErrorCode      string         `json:"errorCode,omitempty"`
	ErrorField     string         `json:"errorField,omitempty"`
	ErrorMessage   string         `json:"errorMessage,omitempty"`
}

var (
	fenceStartRe    = regexp.MustCompile("(?i)```(?:json|javascript|js)?\\s*")
	trailingCommaRe = regexp.MustCompile(`,(\s*[}\]])`)
	currencyStripRe = regexp.MustCompile(`[$€£¥\s]`)
)

// RepairAndValidate deterministically extracts, repairs, and coerces raw LLM output to a Bubble schema.
func RepairAndValidate(raw string, schema SchemaSpec) RepairResult {
	repairs := make([]string, 0, 8)
	addRepair := func(tag string) {
		for _, existing := range repairs {
			if existing == tag {
				return
			}
		}
		repairs = append(repairs, tag)
	}

	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return RepairResult{
			OK:             false,
			RepairsApplied: repairs,
			ErrorCode:      "EMPTY_MODEL_OUTPUT",
			ErrorMessage:   "upstream output was empty",
		}
	}

	// Strip markdown code fences if present.
	if strings.Contains(cleaned, "```") {
		stripped := fenceStartRe.ReplaceAllString(cleaned, "")
		stripped = strings.ReplaceAll(stripped, "```", "")
		stripped = strings.TrimSpace(stripped)
		if stripped != cleaned {
			addRepair("stripped_markdown_fences")
			cleaned = stripped
		}
	}

	// Normalize smart quotes before scanning JSON braces.
	if strings.ContainsAny(cleaned, "“”‘’") {
		replacer := strings.NewReplacer("“", `"`, "”", `"`, "‘", "'", "’", "'")
		cleaned = replacer.Replace(cleaned)
		addRepair("normalized_smart_quotes")
	}

	candidates := extractAllBalancedJSONObjects(cleaned)
	if len(candidates) == 0 {
		return RepairResult{
			OK:             false,
			RepairsApplied: repairs,
			ErrorCode:      "INVALID_JSON_STRUCTURE",
			ErrorMessage:   "no balanced JSON object found in model output",
		}
	}

	var parsed map[string]any
	var normalized string
	var lastParseErr error
	var chosenCandidate balancedCandidate

	for _, cand := range candidates {
		norm, didSingleQuotes, didControl, didLiterals, didComments := sanitizeJSONTokens(cand.raw)
		didTrailing := false
		for {
			next := trailingCommaRe.ReplaceAllString(norm, "$1")
			if next == norm {
				break
			}
			norm = next
			didTrailing = true
		}

		dec := json.NewDecoder(bytes.NewBufferString(norm))
		dec.UseNumber()
		var obj map[string]any
		if err := dec.Decode(&obj); err != nil {
			lastParseErr = err
			normalized = norm
			continue
		}
		parsed = obj
		normalized = norm
		chosenCandidate = cand
		if cand.hadWrapper {
			addRepair("extracted_balanced_json")
		}
		if didSingleQuotes {
			addRepair("converted_single_quoted_tokens")
		}
		if didControl {
			addRepair("escaped_control_chars")
		}
		if didLiterals {
			addRepair("normalized_python_literals")
		}
		if didComments {
			addRepair("stripped_json_comments")
		}
		if didTrailing {
			addRepair("removed_trailing_commas")
		}
		break
	}

	if parsed == nil {
		if chosenCandidate.hadWrapper {
			addRepair("extracted_balanced_json")
		}
		return RepairResult{
			OK:             false,
			RepairedRaw:    normalized,
			RepairsApplied: repairs,
			ErrorCode:      "JSON_PARSE_FAILED",
			ErrorMessage:   fmt.Sprintf("failed to parse repaired JSON: %v", lastParseErr),
		}
	}

	declared := make(map[string]FieldSpec, len(schema.Fields))
	for _, f := range schema.Fields {
		declared[f.Name] = f
	}
	for k := range parsed {
		if _, exists := declared[k]; !exists {
			delete(parsed, k)
			addRepair("pruned_undeclared_keys")
		}
	}

	coerced := make(map[string]any, len(schema.Fields))
	for _, f := range schema.Fields {
		val, exists := parsed[f.Name]
		if !exists || val == nil {
			if f.Required {
				return RepairResult{
					OK:             false,
					RepairedRaw:    normalized,
					RepairsApplied: repairs,
					ErrorCode:      "SCHEMA_REQUIRED_FIELD_MISSING",
					ErrorField:     f.Name,
					ErrorMessage:   fmt.Sprintf("required field %q is missing or null", f.Name),
				}
			}
			coerced[f.Name] = optionalDefault(f.BubbleType)
			if !exists {
				addRepair("filled_optional_default:" + f.Name)
			} else {
				addRepair("coerced_null_to_default:" + f.Name)
			}
			continue
		}

		outVal, tag, err := coerceFieldValue(f, val)
		if err != nil {
			return RepairResult{
				OK:             false,
				RepairedRaw:    normalized,
				RepairsApplied: repairs,
				ErrorCode:      "SCHEMA_TYPE_MISMATCH",
				ErrorField:     f.Name,
				ErrorMessage:   err.Error(),
			}
		}
		if tag != "" {
			addRepair(tag + ":" + f.Name)
		}
		if f.Required && isEmptyRequired(f.BubbleType, outVal) {
			return RepairResult{
				OK:             false,
				RepairedRaw:    normalized,
				RepairsApplied: repairs,
				ErrorCode:      "SCHEMA_REQUIRED_FIELD_MISSING",
				ErrorField:     f.Name,
				ErrorMessage:   fmt.Sprintf("required field %q resolved to an empty value", f.Name),
			}
		}
		coerced[f.Name] = outVal
	}

	canonicalBytes, err := json.MarshalIndent(coerced, "", "  ")
	if err != nil {
		return RepairResult{
			OK:             false,
			RepairsApplied: repairs,
			ErrorCode:      "JSON_MARSHAL_FAILED",
			ErrorMessage:   err.Error(),
		}
	}

	return RepairResult{
		OK:             true,
		RepairedRaw:    string(canonicalBytes),
		Data:           coerced,
		RepairsApplied: repairs,
	}
}

func optionalDefault(bubbleType string) any {
	switch bubbleType {
	case "number":
		return float64(0)
	case "yes/no":
		return false
	case "list of texts":
		return []string{}
	default:
		return ""
	}
}

func isEmptyRequired(bubbleType string, v any) bool {
	switch bubbleType {
	case "text", "enum":
		s, ok := v.(string)
		return !ok || strings.TrimSpace(s) == ""
	case "list of texts":
		arr, ok := v.([]string)
		return !ok || len(arr) == 0
	default:
		return false
	}
}

func coerceFieldValue(f FieldSpec, val any) (any, string, error) {
	switch f.BubbleType {
	case "text":
		switch v := val.(type) {
		case string:
			return strings.TrimSpace(v), "", nil
		case json.Number:
			return v.String(), "coerced_to_text", nil
		case bool:
			return strconv.FormatBool(v), "coerced_to_text", nil
		default:
			b, err := json.Marshal(v)
			if err != nil {
				return nil, "", fmt.Errorf("cannot coerce field %q to text", f.Name)
			}
			return string(b), "coerced_to_text", nil
		}

	case "number":
		switch v := val.(type) {
		case json.Number:
			n, err := v.Float64()
			if err != nil {
				return nil, "", fmt.Errorf("invalid number for field %q", f.Name)
			}
			return n, "", nil
		case float64:
			return v, "", nil
		case string:
			n, err := parseLocaleNumber(v)
			if err != nil {
				return nil, "", fmt.Errorf("cannot parse %q as number for field %q", v, f.Name)
			}
			return n, "coerced_string_to_number", nil
		case bool:
			if v {
				return float64(1), "coerced_bool_to_number", nil
			}
			return float64(0), "coerced_bool_to_number", nil
		default:
			return nil, "", fmt.Errorf("expected number for field %q", f.Name)
		}

	case "yes/no":
		switch v := val.(type) {
		case bool:
			return v, "", nil
		case string:
			b, ok := parseBoolString(v)
			if !ok {
				return nil, "", fmt.Errorf("cannot coerce %q to yes/no for field %q", v, f.Name)
			}
			return b, "coerced_string_to_boolean", nil
		case json.Number:
			n, err := v.Float64()
			if err != nil {
				return nil, "", fmt.Errorf("cannot coerce number to yes/no for field %q", f.Name)
			}
			return n != 0, "coerced_number_to_boolean", nil
		default:
			return nil, "", fmt.Errorf("expected yes/no boolean for field %q", f.Name)
		}

	case "list of texts":
		switch v := val.(type) {
		case []any:
			out := make([]string, 0, len(v))
			coercedItem := false
			for _, elem := range v {
				if elem == nil {
					coercedItem = true
					continue
				}
				switch e := elem.(type) {
				case string:
					trimmed := strings.TrimSpace(e)
					if trimmed != "" {
						out = append(out, trimmed)
					}
				case json.Number:
					out = append(out, e.String())
					coercedItem = true
				case bool:
					out = append(out, strconv.FormatBool(e))
					coercedItem = true
				default:
					b, _ := json.Marshal(e)
					out = append(out, string(b))
					coercedItem = true
				}
			}
			if coercedItem {
				return out, "coerced_list_elements", nil
			}
			return out, "", nil
		case string:
			trimmed := strings.TrimSpace(v)
			if trimmed == "" {
				return []string{}, "coerced_scalar_to_list", nil
			}
			if strings.Contains(trimmed, ",") {
				parts := strings.Split(trimmed, ",")
				out := make([]string, 0, len(parts))
				for _, p := range parts {
					if pt := strings.TrimSpace(p); pt != "" {
						out = append(out, pt)
					}
				}
				return out, "coerced_scalar_to_list", nil
			}
			return []string{trimmed}, "coerced_scalar_to_list", nil
		default:
			return nil, "", fmt.Errorf("expected list of texts for field %q", f.Name)
		}

	case "enum":
		strVal := strings.TrimSpace(fmt.Sprintf("%v", val))
		for _, allowed := range f.EnumValues {
			if strVal == allowed {
				return allowed, "", nil
			}
			if strings.EqualFold(strVal, allowed) {
				return allowed, "normalized_enum_casing", nil
			}
		}
		return nil, "", fmt.Errorf("value %q is not in allowed enum %v for field %q", strVal, f.EnumValues, f.Name)

	default:
		return nil, "", fmt.Errorf("unsupported field type %q", f.BubbleType)
	}
}

func parseLocaleNumber(raw string) (float64, error) {
	cleaned := currencyStripRe.ReplaceAllString(strings.TrimSpace(raw), "")
	// Strip leading currency codes like EUR, USD, GBP, RON.
	cleaned = strings.TrimLeft(cleaned, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz")
	cleaned = strings.TrimRight(cleaned, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz")
	if cleaned == "" {
		return 0, fmt.Errorf("empty number")
	}

	lastComma := strings.LastIndexByte(cleaned, ',')
	lastDot := strings.LastIndexByte(cleaned, '.')

	switch {
	case lastComma >= 0 && lastDot >= 0:
		if lastComma > lastDot {
			// European: 2.480,00 -> 2480.00
			cleaned = strings.ReplaceAll(cleaned, ".", "")
			cleaned = strings.ReplaceAll(cleaned, ",", ".")
		} else {
			// Anglo-Saxon: 1,250.00 -> 1250.00
			cleaned = strings.ReplaceAll(cleaned, ",", "")
		}
	case lastComma >= 0:
		commaCount := strings.Count(cleaned, ",")
		after := cleaned[lastComma+1:]
		if commaCount == 1 && len(after) >= 1 && len(after) <= 2 {
			// Decimal comma: 45,50 -> 45.50
			cleaned = strings.ReplaceAll(cleaned, ",", ".")
		} else {
			// Thousands separator: 1,250 or 1,250,000
			cleaned = strings.ReplaceAll(cleaned, ",", "")
		}
	case lastDot >= 0:
		if strings.Count(cleaned, ".") > 1 {
			// Thousands dots: 1.250.000
			cleaned = strings.ReplaceAll(cleaned, ".", "")
		}
	}

	return strconv.ParseFloat(cleaned, 64)
}

func parseBoolString(raw string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "yes", "y", "1", "on":
		return true, true
	case "false", "no", "n", "0", "off":
		return false, true
	default:
		return false, false
	}
}

type balancedCandidate struct {
	raw        string
	hadWrapper bool
}

func extractAllBalancedJSONObjects(s string) []balancedCandidate {
	var out []balancedCandidate
	offset := 0
	for offset < len(s) {
		rel := strings.IndexByte(s[offset:], '{')
		if rel == -1 {
			break
		}
		start := offset + rel
		depth := 0
		inString := false
		var quoteChar byte
		escaped := false
		closed := false

		for i := start; i < len(s); i++ {
			c := s[i]
			if inString {
				if escaped {
					escaped = false
					continue
				}
				if c == '\\' {
					escaped = true
					continue
				}
				if c == quoteChar {
					inString = false
				}
				continue
			}
			if c == '"' || c == '\'' {
				inString = true
				quoteChar = c
				continue
			}
			if c == '{' {
				depth++
			} else if c == '}' {
				depth--
				if depth == 0 {
					hadWrapper := start > 0 || i < len(s)-1
					out = append(out, balancedCandidate{
						raw:        s[start : i+1],
						hadWrapper: hadWrapper,
					})
					offset = i + 1
					closed = true
					break
				}
			}
		}
		if !closed {
			offset = start + 1
		}
	}
	return out
}

func sanitizeJSONTokens(input string) (string, bool, bool, bool, bool) {
	var out strings.Builder
	out.Grow(len(input) + 16)

	var didSingleQuotes, didControl, didLiterals, didComments bool
	inDouble := false
	inSingle := false
	escaped := false

	for i := 0; i < len(input); i++ {
		c := input[i]
		if inDouble {
			if escaped {
				out.WriteByte(c)
				escaped = false
				continue
			}
			if c == '\\' {
				out.WriteByte(c)
				escaped = true
				continue
			}
			if c == '"' {
				inDouble = false
				out.WriteByte(c)
				continue
			}
			if writeEscapedControl(&out, c) {
				didControl = true
				continue
			}
			out.WriteByte(c)
			continue
		}

		if inSingle {
			if escaped {
				if c == '\'' {
					out.WriteByte('\'')
				} else {
					out.WriteByte('\\')
					out.WriteByte(c)
				}
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == '\'' {
				inSingle = false
				out.WriteByte('"')
				continue
			}
			if c == '"' {
				out.WriteString(`\"`)
				continue
			}
			if writeEscapedControl(&out, c) {
				didControl = true
				continue
			}
			out.WriteByte(c)
			continue
		}

		if c == '"' {
			inDouble = true
			out.WriteByte(c)
			continue
		}
		if c == '\'' {
			inSingle = true
			didSingleQuotes = true
			out.WriteByte('"')
			continue
		}

		// Strip // line comments and /* block comments */ outside strings.
		if c == '/' && i+1 < len(input) {
			if input[i+1] == '/' {
				didComments = true
				i += 2
				for i < len(input) && input[i] != '\n' {
					i++
				}
				out.WriteByte('\n')
				continue
			}
			if input[i+1] == '*' {
				didComments = true
				i += 2
				for i+1 < len(input) && !(input[i] == '*' && input[i+1] == '/') {
					i++
				}
				if i+1 < len(input) {
					i++
				}
				continue
			}
		}

		// Replace Python/JS bare tokens outside string literals.
		if unicode.IsLetter(rune(c)) {
			j := i
			for j < len(input) && (unicode.IsLetter(rune(input[j])) || unicode.IsDigit(rune(input[j])) || input[j] == '_') {
				j++
			}
			word := input[i:j]
			switch word {
			case "None", "undefined", "NaN", "Infinity":
				out.WriteString("null")
				didLiterals = true
			case "True":
				out.WriteString("true")
				didLiterals = true
			case "False":
				out.WriteString("false")
				didLiterals = true
			default:
				out.WriteString(word)
			}
			i = j - 1
			continue
		}

		out.WriteByte(c)
	}

	return out.String(), didSingleQuotes, didControl, didLiterals, didComments
}

func writeEscapedControl(out *strings.Builder, c byte) bool {
	switch c {
	case '\n':
		out.WriteString(`\n`)
		return true
	case '\r':
		out.WriteString(`\r`)
		return true
	case '\t':
		out.WriteString(`\t`)
		return true
	default:
		return false
	}
}
