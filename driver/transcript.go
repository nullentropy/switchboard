package driver

import (
	"bufio"
	"bytes"
	"encoding/json/jsontext"
	"io"
	"log"
	"time"
)

type ReplayLine struct {
	At  time.Time
	Msg map[string]any
}

const (
	inLine = iota
	inMessage
	inUsage
	inBlocks
	inBlock
	inResult
	inResultPart
	inToolResult
	inAttachment
	inOther
)

func transcriptField(in int, key []byte) (int, bool) {
	switch in {
	case inLine:
		switch string(key) {
		case "message":
			return inMessage, true
		case "toolUseResult", "tool_use_result":
			return inToolResult, true
		case "attachment":
			return inAttachment, true
		case "type", "subtype", "origin", "isMeta", "isCompactSummary", "isReplay", "parent_tool_use_id", "compact_metadata", "compactMetadata":
			return inOther, true
		}
		return inOther, false
	case inMessage:
		switch string(key) {
		case "content":
			return inBlocks, true
		case "usage":
			return inUsage, true
		}
		return inOther, false
	case inUsage:
		switch string(key) {
		case "input_tokens", "cache_creation_input_tokens", "cache_read_input_tokens":
			return inOther, true
		}
		return inOther, false
	case inBlock:
		switch string(key) {
		case "signature", "thinking":
			return inOther, false
		case "content":
			return inResult, true
		}
	case inResultPart:
		if string(key) == "source" {
			return inOther, false
		}
	case inToolResult:
		switch string(key) {
		case "filePath", "structuredPatch", "isAsync", "agentId":
			return inOther, true
		}
		return inOther, false
	case inAttachment:
		switch string(key) {
		case "type", "commandMode", "prompt", "origin":
			return inOther, true
		}
		return inOther, false
	}
	return inOther, true
}

func transcriptItem(in int) int {
	switch in {
	case inBlocks:
		return inBlock
	case inResult:
		return inResultPart
	}
	return inOther
}

func replayedKind(kind any) bool {
	return kind == "assistant" || kind == "user" || kind == "system" || kind == "attachment"
}

func replayedLine(m map[string]any) bool {
	switch m["type"] {
	case "assistant", "user":
		return true
	case "system":
		return m["subtype"] == "compact_boundary"
	case "attachment":
		att, _ := m["attachment"].(map[string]any)
		return att["type"] == "queued_command"
	}
	return false
}

type transcriptReader struct {
	dec  *jsontext.Decoder
	name []byte
}

func (r *transcriptReader) open(line []byte) {
	src := bytes.NewBuffer(line)
	if r.dec == nil {
		r.dec = jsontext.NewDecoder(src, jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
		return
	}
	r.dec.Reset(src, jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
}

func (r *transcriptReader) key() ([]byte, error) {
	raw, err := r.dec.ReadValue()
	if err != nil {
		return nil, err
	}
	if bytes.IndexByte(raw, '\\') < 0 {
		r.name = append(r.name[:0], raw[1:len(raw)-1]...)
	} else {
		r.name, _ = jsontext.AppendUnquote(r.name[:0], raw)
	}
	return r.name, nil
}

func (r *transcriptReader) value(in int) (any, error) {
	tok, err := r.dec.ReadToken()
	if err != nil {
		return nil, err
	}
	switch tok.Kind() {
	case '{':
		m := map[string]any{}
		for r.dec.PeekKind() != '}' {
			name, err := r.key()
			if err != nil {
				return nil, err
			}
			next, keep := transcriptField(in, name)
			if !keep {
				if err := r.dec.SkipValue(); err != nil {
					return nil, err
				}
				continue
			}
			key := string(name)
			v, err := r.value(next)
			if err != nil {
				return nil, err
			}
			if in == inBlock && key == "source" && m["type"] == "image" {
				if im, ok := replayImage(v); ok {
					v = im
				}
			}
			m[key] = v
		}
		_, err := r.dec.ReadToken()
		return m, err
	case '[':
		list := []any{}
		for r.dec.PeekKind() != ']' {
			v, err := r.value(transcriptItem(in))
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		_, err := r.dec.ReadToken()
		return list, err
	case '"':
		return tok.String(), nil
	case '0':
		return tok.Float()
	case 't', 'f':
		return tok.Bool(), nil
	}
	return nil, nil
}

func (r *transcriptReader) member(m map[string]any, name []byte, unused bool) error {
	next, keep := transcriptField(inLine, name)
	if !keep || unused || next == inToolResult && r.dec.PeekKind() != '{' {
		return r.dec.SkipValue()
	}
	key := string(name)
	v, err := r.value(next)
	m[key] = v
	return err
}

func (r *transcriptReader) read(line []byte) (m map[string]any, stamp string, ok bool) {
	r.open(line)
	if tok, err := r.dec.ReadToken(); err != nil || tok.Kind() != '{' {
		return nil, "", false
	}
	m = map[string]any{}
	side, unused := false, false
	for r.dec.PeekKind() != '}' {
		name, err := r.key()
		if err != nil {
			return nil, "", false
		}
		switch string(name) {
		case "timestamp":
			var v any
			v, err = r.value(inOther)
			stamp, _ = v.(string)
		case "isSidechain":
			var v any
			v, err = r.value(inOther)
			side, _ = v.(bool)
		case "type":
			err = r.member(m, name, false)
			unused = !replayedKind(m["type"])
		default:
			err = r.member(m, name, unused || side)
		}
		if err != nil {
			return nil, "", false
		}
	}
	if _, err := r.dec.ReadToken(); err != nil {
		return nil, "", false
	}
	if _, err := r.dec.ReadToken(); err != io.EOF || side {
		return nil, "", false
	}
	if !replayedLine(m) {
		m = nil
	}
	return m, stamp, true
}

func ReadTranscript(src io.Reader, until time.Time) []ReplayLine {
	sc := bufio.NewScanner(src)
	sc.Buffer(make([]byte, 0, 64<<10), 64<<20)
	var r transcriptReader
	var out []ReplayLine
	for sc.Scan() {
		m, stamp, ok := r.read(sc.Bytes())
		if !ok {
			continue
		}
		l := ReplayLine{Msg: m}
		if at, err := time.Parse(time.RFC3339, stamp); err == nil {
			if !until.IsZero() && !at.Before(until) {
				break
			}
			l.At = at
		}
		switch last := len(out) - 1; {
		case l.Msg == nil && l.At.IsZero():
		case l.Msg == nil && last >= 0 && out[last].Msg == nil:
			out[last].At = l.At
		default:
			out = append(out, l)
		}
	}
	if err := sc.Err(); err != nil {
		log.Printf("transcript: %v; history after %d lines is not shown", err, len(out))
	}
	return out
}
