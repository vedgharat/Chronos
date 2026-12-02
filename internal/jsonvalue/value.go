// Package jsonvalue compares JSON values without converting numbers to floats.
package jsonvalue

import (
	"bytes"
	"encoding/json"
	"math/big"
	"strings"
)

// Decode uses JSON number tokens to preserve their full precision.
func Decode(raw json.RawMessage) (any, error) {
	var value any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&value); err != nil {
		return nil, err
	}
	return value, nil
}

func EqualRaw(left, right json.RawMessage) bool {
	if bytes.Equal(left, right) {
		return true
	}
	a, ea := Decode(left)
	b, eb := Decode(right)
	return ea == nil && eb == nil && Equal(a, b)
}

func Equal(a, b any) bool {
	switch value := a.(type) {
	case map[string]any:
		other, ok := b.(map[string]any)
		if !ok || len(value) != len(other) {
			return false
		}
		for k, v := range value {
			w, exists := other[k]
			if !exists || !Equal(v, w) {
				return false
			}
		}
		return true
	case []any:
		other, ok := b.([]any)
		if !ok || len(value) != len(other) {
			return false
		}
		for i, v := range value {
			if !Equal(v, other[i]) {
				return false
			}
		}
		return true
	case json.Number:
		other, ok := b.(json.Number)
		return ok && (value == other || number(value.String()) == number(other.String()))
	case string:
		other, ok := b.(string)
		return ok && value == other
	case bool:
		other, ok := b.(bool)
		return ok && value == other
	default:
		return a == nil && b == nil
	}
}

// Canonicalize only the significand and exponent. Expanding 1e1000000000
// would let a short evidence record consume an arbitrarily large allocation.
func number(text string) string {
	sign := ""
	if strings.HasPrefix(text, "-") {
		sign, text = "-", text[1:]
	}
	mantissa, exponentText, _ := strings.Cut(strings.ToLower(text), "e")
	head, tail, _ := strings.Cut(mantissa, ".")
	unpadded := strings.TrimLeft(head+tail, "0")
	digits := strings.TrimRight(unpadded, "0")
	if digits == "" {
		return "0"
	}
	var exponent big.Int
	if exponentText != "" {
		exponent.SetString(exponentText, 10)
	}
	exponent.Add(&exponent, big.NewInt(int64(len(unpadded)-len(digits)-len(tail))))
	return sign + digits + "e" + exponent.String()
}
