package pii

import (
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strings"
)

// Finding describes one masked PII value without exposing the raw secret in logs.
type Finding struct {
	Token    string `json:"token"`
	Category string `json:"category"`
	Preview  string `json:"preview"`
}

// Vault holds reversible token mappings for a single request.
type Vault struct {
	TokenToValue map[string]string
	valueToToken map[string]string
	counters     map[string]int
	Findings     []Finding
}

// MaskResult summarizes what was masked before sending text to an LLM.
type MaskResult struct {
	MaskedText string    `json:"maskedText"`
	Findings   []Finding `json:"findings"`
	Count      int       `json:"count"`
}

var (
	emailRe = regexp.MustCompile(`[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}`)
	ibanRe  = regexp.MustCompile(`\b[A-Z]{2}[0-9]{2}(?:[ ]?[A-Z0-9]){10,28}\b`)
	cardRe  = regexp.MustCompile(`\b(?:[0-9][ \-]?){13,19}\b`)
	phoneRe = regexp.MustCompile(`(?:\+[1-9](?:[ \-.]?(?:\(\d{1,4}\)|\d{1,4})){1,5}[ \-.]?\d{2,4}|00[1-9]\d{7,13})`)
)

type spanMatch struct {
	start    int
	end      int
	category string
	raw      string
}

// NewVault creates a fresh per-request PII vault.
func NewVault() *Vault {
	return &Vault{
		TokenToValue: make(map[string]string),
		valueToToken: make(map[string]string),
		counters:     make(map[string]int),
		Findings:     make([]Finding, 0),
	}
}

// Mask scans input text and replaces emails, IBANs, cards, and E.164 phones with deterministic tokens.
func (v *Vault) Mask(input string) MaskResult {
	if strings.TrimSpace(input) == "" {
		return MaskResult{MaskedText: input, Findings: v.Findings, Count: len(v.Findings)}
	}

	candidates := make([]spanMatch, 0, 8)

	for _, idx := range emailRe.FindAllStringIndex(input, -1) {
		candidates = append(candidates, spanMatch{idx[0], idx[1], "email", input[idx[0]:idx[1]]})
	}
	for _, idx := range ibanRe.FindAllStringIndex(input, -1) {
		raw := input[idx[0]:idx[1]]
		if isValidIBAN(raw) {
			candidates = append(candidates, spanMatch{idx[0], idx[1], "iban", raw})
		}
	}
	for _, idx := range cardRe.FindAllStringIndex(input, -1) {
		raw := strings.TrimSpace(input[idx[0]:idx[1]])
		if isValidLuhn(raw) {
			candidates = append(candidates, spanMatch{idx[0], idx[1], "card", input[idx[0]:idx[1]]})
		}
	}
	for _, idx := range phoneRe.FindAllStringIndex(input, -1) {
		raw := input[idx[0]:idx[1]]
		digits := extractDigits(raw)
		if len(digits) >= 8 && len(digits) <= 15 {
			candidates = append(candidates, spanMatch{idx[0], idx[1], "phone", raw})
		}
	}

	// Sort by start offset, then higher specificity priority (email < iban < card < phone).
	priority := map[string]int{"email": 1, "iban": 2, "card": 3, "phone": 4}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].start != candidates[j].start {
			return candidates[i].start < candidates[j].start
		}
		if priority[candidates[i].category] != priority[candidates[j].category] {
			return priority[candidates[i].category] < priority[candidates[j].category]
		}
		return (candidates[i].end - candidates[i].start) > (candidates[j].end - candidates[j].start)
	})

	selected := make([]spanMatch, 0, len(candidates))
	lastEnd := 0
	for _, c := range candidates {
		if c.start < lastEnd {
			continue
		}
		selected = append(selected, c)
		lastEnd = c.end
	}

	var b strings.Builder
	b.Grow(len(input))
	cursor := 0
	for _, m := range selected {
		b.WriteString(input[cursor:m.start])
		tok := v.registerToken(m.category, m.raw)
		b.WriteString(tok)
		cursor = m.end
	}
	b.WriteString(input[cursor:])

	return MaskResult{
		MaskedText: b.String(),
		Findings:   v.Findings,
		Count:      len(v.Findings),
	}
}

func (v *Vault) registerToken(category, raw string) string {
	normKey := category + ":" + strings.TrimSpace(raw)
	if tok, ok := v.valueToToken[normKey]; ok {
		return tok
	}
	v.counters[category]++
	tok := fmt.Sprintf("__PII_%s_%d__", strings.ToUpper(category), v.counters[category])
	v.valueToToken[normKey] = tok
	v.TokenToValue[tok] = raw
	v.Findings = append(v.Findings, Finding{
		Token:    tok,
		Category: category,
		Preview:  redactPreview(category, raw),
	})
	return tok
}

// RestoreMap replaces vault tokens inside string and string-slice fields of a Bubble payload.
func (v *Vault) RestoreMap(data map[string]any) (map[string]any, int) {
	if len(v.TokenToValue) == 0 || data == nil {
		return data, 0
	}
	out := make(map[string]any, len(data))
	restored := 0
	for k, val := range data {
		switch typed := val.(type) {
		case string:
			newStr, count := v.restoreString(typed)
			restored += count
			out[k] = newStr
		case []string:
			cp := make([]string, len(typed))
			for i, item := range typed {
				newStr, count := v.restoreString(item)
				restored += count
				cp[i] = newStr
			}
			out[k] = cp
		default:
			out[k] = val
		}
	}
	return out, restored
}

func (v *Vault) restoreString(s string) (string, int) {
	if !strings.Contains(s, "__PII_") {
		return s, 0
	}
	count := 0
	res := s
	for tok, orig := range v.TokenToValue {
		if strings.Contains(res, tok) {
			n := strings.Count(res, tok)
			res = strings.ReplaceAll(res, tok, orig)
			count += n
		}
	}
	return res, count
}

func redactPreview(category, raw string) string {
	s := strings.TrimSpace(raw)
	switch category {
	case "email":
		parts := strings.SplitN(s, "@", 2)
		if len(parts) == 2 && len(parts[0]) > 0 {
			return parts[0][:1] + "***@" + parts[1]
		}
		return "***@***"
	case "iban":
		compact := strings.ReplaceAll(s, " ", "")
		if len(compact) >= 8 {
			return compact[:4] + "****" + compact[len(compact)-4:]
		}
		return "IBAN****"
	case "card":
		digits := extractDigits(s)
		if len(digits) >= 4 {
			return "****-****-****-" + digits[len(digits)-4:]
		}
		return "CARD****"
	default:
		if len(s) >= 6 {
			return s[:3] + "***" + s[len(s)-2:]
		}
		return "***"
	}
}

func extractDigits(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func isValidLuhn(raw string) bool {
	digits := extractDigits(raw)
	if len(digits) < 13 || len(digits) > 19 {
		return false
	}
	sum := 0
	alt := false
	for i := len(digits) - 1; i >= 0; i-- {
		d := int(digits[i] - '0')
		if alt {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		alt = !alt
	}
	return sum%10 == 0
}

func isValidIBAN(raw string) bool {
	compact := strings.ToUpper(strings.ReplaceAll(raw, " ", ""))
	if len(compact) < 15 || len(compact) > 34 {
		return false
	}
	rearranged := compact[4:] + compact[:4]
	var numeric strings.Builder
	numeric.Grow(len(rearranged) * 2)
	for i := 0; i < len(rearranged); i++ {
		c := rearranged[i]
		if c >= '0' && c <= '9' {
			numeric.WriteByte(c)
		} else if c >= 'A' && c <= 'Z' {
			numeric.WriteString(fmt.Sprintf("%d", int(c-'A')+10))
		} else {
			return false
		}
	}
	num, ok := new(big.Int).SetString(numeric.String(), 10)
	if !ok {
		return false
	}
	mod := new(big.Int).Mod(num, big.NewInt(97))
	return mod.Int64() == 1
}
