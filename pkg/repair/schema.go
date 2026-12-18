package repair

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const MaxSchemaFields = 25

var validFieldNameRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]{0,63}$`)
var validSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9\-]{1,63}$`)

// FieldSpec describes one Bubble API Connector output field.
type FieldSpec struct {
	Name        string   `json:"name"`
	BubbleType  string   `json:"bubbleType"`
	Required    bool     `json:"required"`
	PIIMask     bool     `json:"piiMask"`
	EnumValues  []string `json:"enumValues,omitempty"`
	Description string   `json:"description,omitempty"`
}

// SchemaSpec represents a versioned Bubble output contract.
type SchemaSpec struct {
	ID           string      `json:"id,omitempty"`
	Slug         string      `json:"slug"`
	Name         string      `json:"name"`
	Description  string      `json:"description"`
	Version      int         `json:"version"`
	Status       string      `json:"status"`
	SystemPrompt string      `json:"systemPrompt"`
	Fields       []FieldSpec `json:"fields"`
	UpdatedAt    string      `json:"updatedAt,omitempty"`
}

// CanonicalBubbleType normalizes aliases (string, boolean, string[]) to Bubble's type labels.
func CanonicalBubbleType(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "text", "string":
		return "text", true
	case "number", "float", "integer", "int":
		return "number", true
	case "yes/no", "yesno", "boolean", "bool":
		return "yes/no", true
	case "list of texts", "list", "string[]", "array":
		return "list of texts", true
	case "enum":
		return "enum", true
	default:
		return "", false
	}
}

// ValidateSchema enforces structural limits and Bubble type rules on a SchemaSpec.
func ValidateSchema(s *SchemaSpec) error {
	if s == nil {
		return errors.New("schema is required")
	}
	s.Slug = strings.ToLower(strings.TrimSpace(s.Slug))
	s.Name = strings.TrimSpace(s.Name)
	if !validSlugRe.MatchString(s.Slug) {
		return errors.New("schema slug must match ^[a-z0-9][a-z0-9-]{1,63}$")
	}
	if s.Name == "" || len(s.Name) > 80 {
		return errors.New("schema name must be between 1 and 80 characters")
	}
	if len(s.Fields) == 0 {
		return errors.New("schema must define at least 1 field")
	}
	if len(s.Fields) > MaxSchemaFields {
		return fmt.Errorf("schema exceeds maximum of %d fields", MaxSchemaFields)
	}

	seen := make(map[string]struct{}, len(s.Fields))
	for i := range s.Fields {
		f := &s.Fields[i]
		f.Name = strings.TrimSpace(f.Name)
		if !validFieldNameRe.MatchString(f.Name) {
			return fmt.Errorf("invalid field name %q: must start with a letter and use letters, digits, or _", f.Name)
		}
		if _, dup := seen[f.Name]; dup {
			return fmt.Errorf("duplicate field name %q", f.Name)
		}
		seen[f.Name] = struct{}{}

		canon, ok := CanonicalBubbleType(f.BubbleType)
		if !ok {
			return fmt.Errorf("unsupported bubbleType %q on field %q", f.BubbleType, f.Name)
		}
		f.BubbleType = canon

		if canon == "enum" {
			cleaned := make([]string, 0, len(f.EnumValues))
			for _, v := range f.EnumValues {
				trimmed := strings.TrimSpace(v)
				if trimmed != "" {
					cleaned = append(cleaned, trimmed)
				}
			}
			if len(cleaned) == 0 {
				return fmt.Errorf("enum field %q must specify at least one allowed value", f.Name)
			}
			f.EnumValues = cleaned
		}
	}

	if s.Version < 1 {
		s.Version = 1
	}
	switch strings.ToUpper(strings.TrimSpace(s.Status)) {
	case "PUBLISHED":
		s.Status = "PUBLISHED"
	default:
		s.Status = "DRAFT"
	}
	return nil
}
