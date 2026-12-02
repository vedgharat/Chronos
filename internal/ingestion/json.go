package ingestion

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type object map[string]any

func (o object) str(key string) string {
	value, _ := o[key].(string)
	return value
}

func (o object) scalarID(key string) string {
	switch v := o[key].(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	}
	return ""
}

func (o object) nested(key string) object {
	value, _ := o[key].(object)
	return value
}

func decodeValue(data []byte) (any, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("record is not valid UTF-8")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	value, err := decodeToken(decoder, 0)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected text after JSON value")
	}
	return value, nil
}

func decodeToken(decoder *json.Decoder, depth int) (any, error) {
	if depth > 64 {
		return nil, errors.New("record exceeds maximum nesting depth")
	}
	token, err := decoder.Token()
	if err != nil {
		return nil, errors.New("record contains malformed JSON")
	}
	switch token {
	case json.Delim('{'):
		return decodeObject(decoder, depth)
	case json.Delim('['):
		values := make([]any, 0)
		for decoder.More() {
			value, err := decodeToken(decoder, depth+1)
			if err != nil {
				return nil, err
			}
			values = append(values, value)
		}
		if _, err := decoder.Token(); err != nil {
			return nil, errors.New("record contains an unterminated array")
		}
		return values, nil
	}
	switch value := token.(type) {
	case string:
		if strings.ContainsRune(value, 0) {
			return nil, errors.New("record contains a NUL string character")
		}
	case json.Number:
		if !boundedDecimal(value.String()) {
			return nil, errors.New("record number exceeds the supported decimal range")
		}
	case json.Delim:
		return nil, errors.New("record contains an unexpected delimiter")
	}
	return token, nil
}

func decodeObject(decoder *json.Decoder, depth int) (object, error) {
	result := make(object)
	for decoder.More() {
		k, err := decoder.Token()
		key, ok := k.(string)
		if err != nil || !ok || strings.ContainsRune(key, 0) {
			return nil, errors.New("record contains an invalid object key")
		}
		if _, exists := result[key]; exists {
			return nil, errors.New("record contains a duplicate object key")
		}
		value, err := decodeToken(decoder, depth+1)
		if err != nil {
			return nil, err
		}
		result[key] = value
	}
	if _, err := decoder.Token(); err != nil {
		return nil, errors.New("record contains an unterminated object")
	}
	return result, nil
}

func boundedDecimal(value string) bool {
	if len(value) > 1024 {
		return false
	}
	e := strings.IndexAny(value, "eE")
	if e < 0 {
		return true
	}
	exp, err := strconv.Atoi(value[e+1:])
	return err == nil && exp >= -4096 && exp <= 4096
}

func observationTime(value any) (time.Time, bool) {
	var t time.Time
	switch v := value.(type) {
	case string:
		parsed, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			return t, false
		}
		t = parsed.UTC().Truncate(time.Microsecond)
	case json.Number:
		number, ok := new(big.Rat).SetString(v.String())
		if !ok {
			return t, false
		}
		scaled := new(big.Int).Mul(number.Num(), big.NewInt(1_000_000))
		scaled.Div(scaled, number.Denom())
		if !scaled.IsInt64() {
			return t, false
		}
		t = time.UnixMicro(scaled.Int64()).UTC()
	default:
		return t, false
	}
	return t, !t.IsZero() && t.Year() >= 1 && t.Year() <= 9999
}

func supportedVersion(version string) bool {
	if version == "" {
		return true
	}
	major, minor, hasMinor := strings.Cut(version, ".")
	if major != "1" {
		return false
	}
	if !hasMinor {
		return true
	}
	_, err := strconv.ParseUint(minor, 10, 32)
	return err == nil
}
