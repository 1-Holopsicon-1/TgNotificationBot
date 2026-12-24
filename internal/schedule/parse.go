package schedule

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Parse decodes the semester (session=0) and session (session=1) dmami
// payloads for group. Nil, empty or malformed parts never panic and decode to
// an empty grid; an error is returned only when both non-empty payloads are
// invalid JSON.
func Parse(group string, semRaw, sesRaw []byte) (*Schedule, error) {
	sem, semInvalid := decodeResponse(semRaw)
	ses, sesInvalid := decodeResponse(sesRaw)
	if semInvalid && sesInvalid {
		return nil, fmt.Errorf("parse dmami schedule for group %q: both payloads are invalid JSON", group)
	}
	return &Schedule{Sem: sem, Ses: ses}, nil
}

func decodeResponse(raw []byte) (Response, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return emptyResponse(), false
	}
	if !json.Valid(trimmed) {
		return emptyResponse(), true
	}
	var resp Response
	// Syntactically valid JSON with an unexpected shape is tolerated: keep
	// whatever decoded and leave missing pieces empty.
	_ = json.Unmarshal(trimmed, &resp)
	if resp.Grid == nil {
		resp.Grid = map[string]map[string][]Lesson{}
	}
	return resp, false
}

func emptyResponse() Response {
	return Response{Grid: map[string]map[string][]Lesson{}}
}

// UnmarshalJSON tolerates both shapes the API uses for "teachers": an array
// of {"id","name"} objects (seen in real responses) and an array of plain
// names. The exported field stays []string with the names.
func (l *Lesson) UnmarshalJSON(data []byte) error {
	type lessonAlias Lesson
	aux := struct {
		*lessonAlias
		Teachers json.RawMessage `json:"teachers"`
	}{lessonAlias: (*lessonAlias)(l)}
	_ = json.Unmarshal(data, &aux)
	l.Teachers = decodeTeachers(aux.Teachers)
	return nil
}

func decodeTeachers(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var names []string
	if err := json.Unmarshal(raw, &names); err == nil {
		return names
	}
	var objects []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(raw, &objects); err != nil {
		return nil
	}
	names = make([]string, 0, len(objects))
	for _, obj := range objects {
		names = append(names, obj.Name)
	}
	return names
}
