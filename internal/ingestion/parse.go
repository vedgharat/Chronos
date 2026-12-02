// Package ingestion validates and normalizes local AWS evidence exports.
package ingestion

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"

	"chronos/internal/domain"
)

const (
	MaxDecodedBytes = 128 << 20
	MaxRecordBytes  = 4 << 20
	MaxRecords      = 200_000
	maxFields       = 256
)

const (
	Accepted    = "accepted"
	Rejected    = "rejected"
	Unsupported = "unsupported"
)

var ErrInputLimit = errors.New("decoded evidence exceeds an input limit")

type Item struct {
	Record      domain.Record
	Disposition string
	Reason      string
	Locator     string
}

// Parse reads one JSON document and calls emit for each well-framed record.
// The caller must stage emitted records until Parse returns nil. A trailer,
// wrapper, or gzip checksum error can invalidate earlier callbacks.
func Parse(ctx context.Context, src io.Reader, encoding string, emit func(Item) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	switch encoding {
	case "identity", "":
	case "gzip":
		stream, err := gzip.NewReader(src)
		if err != nil {
			return fmt.Errorf("open gzip evidence: %w", err)
		}
		defer stream.Close()
		src = stream
	default:
		return errors.New("unsupported evidence encoding")
	}
	budget := &readBudget{ctx: ctx, src: src}
	p := parser{ctx: ctx, budget: budget, decoder: json.NewDecoder(budget), emit: emit}
	p.decoder.UseNumber()
	p.permitRecord()
	root, err := p.decoder.Token()
	if err != nil {
		return fmt.Errorf("read evidence document: %w", err)
	}
	switch root {
	case json.Delim('{'):
		err = p.document()
	case json.Delim('['):
		err = p.records("", "")
	default:
		err = errors.New("evidence document must be a JSON object or array")
	}
	if err != nil {
		return err
	}
	if p.count == 0 {
		return errors.New("evidence document contains no records")
	}
	p.permitRecord()
	if _, err := p.decoder.Token(); !errors.Is(err, io.EOF) {
		if err != nil {
			return fmt.Errorf("read evidence trailer: %w", err)
		}
		return errors.New("unexpected data after evidence document")
	}
	return nil
}

type parser struct {
	ctx     context.Context
	budget  *readBudget
	decoder *json.Decoder
	emit    func(Item) error
	count   int
}

func (p *parser) permitRecord() {
	// Reserve one byte to distinguish a complete value at the boundary from
	// truncated input. Each record is also checked before normalization.
	p.budget.end = min(p.decoder.InputOffset()+MaxRecordBytes+1, MaxDecodedBytes+1)
}

func (p *parser) document() error {
	fields := make(map[string]json.RawMessage)
	start := p.decoder.InputOffset() - 1
	hasEnvelope := false
	for {
		p.permitRecord()
		if !p.decoder.More() {
			break
		}
		if len(fields) >= maxFields {
			return ErrInputLimit
		}
		token, err := p.decoder.Token()
		if err != nil {
			return fmt.Errorf("read evidence property: %w", err)
		}
		name, ok := token.(string)
		if !ok {
			return errors.New("invalid evidence property")
		}
		if _, exists := fields[name]; exists {
			return errors.New("duplicate evidence document property")
		}
		p.permitRecord()
		switch name {
		case "Records", "Events", "events", "configurationItems", "ConfigurationItems", "ConfigurationRecordersStatus", "configurationRecordersStatus":
			if hasEnvelope {
				return errors.New("multiple record arrays in one evidence envelope")
			}
			delimiter, err := p.decoder.Token()
			if err != nil {
				return fmt.Errorf("read evidence record array: %w", err)
			}
			if delimiter != json.Delim('[') {
				return errors.New("evidence envelope property must contain an array")
			}
			if err := p.records("/"+name, name); err != nil {
				return err
			}
			for metadata := range fields {
				fields[metadata] = nil
			}
			fields[name] = nil
			hasEnvelope = true
		default:
			var raw json.RawMessage
			if err := p.decoder.Decode(&raw); err != nil {
				return fmt.Errorf("read evidence property value: %w", err)
			}
			fields[name] = nil
			if !hasEnvelope {
				fields[name] = raw
			}
		}
		if !hasEnvelope && p.decoder.InputOffset()-start > MaxRecordBytes {
			return ErrInputLimit
		}
	}
	if _, err := p.decoder.Token(); err != nil {
		return fmt.Errorf("close evidence document: %w", err)
	}
	if hasEnvelope {
		return nil
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	return p.item(raw, "", "")
}

func (p *parser) records(prefix, envelope string) error {
	for index := 0; ; index++ {
		p.permitRecord()
		if !p.decoder.More() {
			break
		}
		var raw json.RawMessage
		if err := p.decoder.Decode(&raw); err != nil {
			return fmt.Errorf("read evidence record %d: %w", index, err)
		}
		if err := p.item(raw, prefix+"/"+strconv.Itoa(index), envelope); err != nil {
			return err
		}
	}
	if _, err := p.decoder.Token(); err != nil {
		return fmt.Errorf("close evidence records: %w", err)
	}
	return nil
}

func (p *parser) item(raw json.RawMessage, locator, envelope string) error {
	if err := p.ctx.Err(); err != nil {
		return err
	}
	if len(raw) > MaxRecordBytes || p.count >= MaxRecords {
		return ErrInputLimit
	}
	p.count++
	i := normalize(raw, locator, envelope)
	i.Record.Evidence.Locator = i.Locator
	return p.emit(i)
}

type readBudget struct {
	ctx context.Context
	src io.Reader
	pos int64
	end int64
}

func (r *readBudget) Read(buf []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if remaining := r.end - r.pos; remaining <= 0 {
		return 0, ErrInputLimit
	} else if int64(len(buf)) > remaining {
		buf = buf[:remaining]
	}
	n, err := r.src.Read(buf)
	r.pos += int64(n)
	if r.pos > MaxDecodedBytes {
		return n, ErrInputLimit
	}
	return n, err
}
