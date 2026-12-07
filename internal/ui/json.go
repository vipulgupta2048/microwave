package ui

import (
	"encoding/json"
	"fmt"
	"sort"
)

// Emit prints the command's JSON object on stdout: the envelope
// {"schema":1,"ok":true,"command":...} followed by the payload's fields.
// A payload that is not an object is placed under "result". It is a no-op
// outside --json mode, so commands call it unconditionally.
func (o *Out) Emit(command string, payload any) {
	o.EmitResult(command, true, payload)
}

// EmitResult is Emit with an explicit "ok", for commands that ran but whose
// outcome failed (exec with a non-zero guest exit code).
func (o *Out) EmitResult(command string, ok bool, payload any) {
	if !o.JSON {
		return
	}
	o.writeJSON(ok, command, payload)
}

// writeJSON writes one object, envelope keys first, payload keys sorted.
func (o *Out) writeJSON(ok bool, command string, payload any) {
	fields, err := objectFields(payload)
	if err != nil {
		fields = map[string]json.RawMessage{"result": json.RawMessage(`null`)}
	}
	delete(fields, "schema")
	delete(fields, "ok")
	delete(fields, "command")
	buf := fmt.Appendf(nil, `{"schema":%d,"ok":%t,"command":%s`, SchemaVersion, ok, quote(command))
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		buf = fmt.Appendf(buf, `,%s:%s`, quote(key), fields[key])
	}
	buf = append(buf, '}', '\n')
	o.W.Write(buf)
}

// objectFields turns any payload into top-level JSON fields.
func objectFields(payload any) (map[string]json.RawMessage, error) {
	if payload == nil {
		return map[string]json.RawMessage{}, nil
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	fields := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return map[string]json.RawMessage{"result": raw}, nil
	}
	return fields, nil
}

func quote(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}
