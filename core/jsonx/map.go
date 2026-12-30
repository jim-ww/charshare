package jsonx

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"iter"
	"maps"
	"slices"
)

// Map is a JSON object that keeps its order, as JavaScript objects do. The
// zero value is ready to use.
type Map[V any] struct {
	keys   []string
	values map[string]V
}

func (m *Map[V]) Get(key string) (V, bool) {
	v, ok := m.values[key]
	return v, ok
}

func (m *Map[V]) Set(key string, value V) {
	if m.values == nil {
		m.values = map[string]V{}
	}
	if _, ok := m.values[key]; !ok {
		m.keys = append(m.keys, key)
	}
	m.values[key] = value
}

func (m *Map[V]) Delete(key string) {
	if _, ok := m.values[key]; ok {
		delete(m.values, key)
		m.keys = slices.DeleteFunc(m.keys, func(k string) bool { return k == key })
	}
}

// Clone returns a copy that can be changed without affecting m.
func (m *Map[V]) Clone() Map[V] {
	return Map[V]{slices.Clone(m.keys), maps.Clone(m.values)}
}

func (m *Map[V]) Len() int { return len(m.keys) }

func (m *Map[V]) All() iter.Seq2[string, V] {
	return func(yield func(string, V) bool) {
		for _, key := range m.keys {
			if !yield(key, m.values[key]) {
				return
			}
		}
	}
}

func (m Map[V]) MarshalJSONTo(e *jsontext.Encoder) error {
	if err := e.WriteToken(jsontext.BeginObject); err != nil {
		return err
	}
	for _, key := range m.keys {
		if err := e.WriteToken(jsontext.String(key)); err != nil {
			return err
		}
		if err := json.MarshalEncode(e, m.values[key]); err != nil {
			return err
		}
	}
	return e.WriteToken(jsontext.EndObject)
}

func (m *Map[V]) UnmarshalJSONFrom(d *jsontext.Decoder) error {
	*m = Map[V]{}
	start, err := d.ReadToken()
	if err != nil {
		return err
	}
	switch start.Kind() {
	case 'n':
		return nil
	case '{':
	default:
		return fmt.Errorf("expected an object, got %s", start.Kind())
	}
	for d.PeekKind() != '}' {
		name, err := d.ReadToken()
		if err != nil {
			return err
		}
		key := name.String()
		var value V
		if err := json.UnmarshalDecode(d, &value); err != nil {
			return err
		}
		m.Set(key, value)
	}
	_, err = d.ReadToken()
	return err
}
