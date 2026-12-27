package data

import (
	"encoding/json/jsontext"
	"errors"
	"uuid"

	"charshare/core/jsonx"
)

var (
	errPersonaNotFound = errors.New("Persona not found.")
	errOnlyPersona     = errors.New("Can't delete your only persona.")
	errNotPersona      = errors.New("Not a valid persona export.")
)

const anonymous = "User"

// Persona is who the user plays as in a chat. It is never published.
type Persona struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// AutoName shows the profile's username instead of Name, until the user
	// changes it.
	AutoName  bool           `json:"auto_name"`
	CreatedAt Time           `json:"created_at"`
	Unknown   jsontext.Value `json:",embed"`
}

// DisplayName returns the name to show, given the profile's username.
func (p *Persona) DisplayName(username string) string {
	name := p.Name
	if p.AutoName {
		name = username
	}
	if name = jsonx.TrimSpace(name); name == "" {
		return anonymous
	}
	return name
}

func (d *Data) username() (string, error) {
	var profile struct {
		Username string `json:"username"`
	}
	_, err := d.vault.Get(profileKey, &profile)
	return profile.Username, err
}

// Personas returns all readable personas in the order they were added. There
// is always at least one.
func (d *Data) Personas() ([]*Persona, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	items, err := d.load(personasKey)
	if err != nil {
		return nil, err
	}
	var personas []*Persona
	for _, raw := range items.All() {
		var p Persona
		if decode(raw, "persona", &p) == nil {
			personas = append(personas, &p)
		}
	}
	if len(personas) == 0 {
		first := &Persona{ID: uuid.NewV4().String(), AutoName: true, CreatedAt: d.timestamp()}
		if err := put(d, personasKey, first.ID, first); err != nil {
			return nil, err
		}
		personas = append(personas, first)
	}
	return personas, nil
}

func (d *Data) Persona(id string) (*Persona, error) {
	items, err := d.load(personasKey)
	if err != nil {
		return nil, err
	}
	raw, ok := items.Get(id)
	if !ok {
		return nil, errPersonaNotFound
	}
	var p Persona
	return &p, decode(raw, "persona", &p)
}

func (d *Data) CreatePersona(name, description string) (*Persona, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p := &Persona{ID: uuid.NewV4().String(), Name: name, Description: description, CreatedAt: d.timestamp()}
	return p, put(d, personasKey, p.ID, p)
}

func (d *Data) UpdatePersona(id, name, description string) (*Persona, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, err := d.Persona(id)
	if err != nil {
		return nil, err
	}
	username, err := d.username()
	if err != nil {
		return nil, err
	}
	// Saving the form with the automatic name in it must not freeze that name.
	if jsonx.TrimSpace(name) != p.DisplayName(username) {
		p.AutoName = false
	}
	p.Name, p.Description = name, description
	return p, put(d, personasKey, id, p)
}

func (d *Data) DeletePersona(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	items, err := d.load(personasKey)
	if err != nil {
		return err
	}
	if items.Len() <= 1 {
		return errOnlyPersona
	}
	items.Delete(id)
	return d.vault.Set(personasKey, items)
}

// RestorePersona adds a persona from a backup under its original ID.
func (d *Data) RestorePersona(p *Persona, replace bool) (Restored, error) {
	return restore(d, personasKey, p.ID, p, replace)
}

func (d *Data) ExportPersona(id string) (string, error) {
	p, err := d.Persona(id)
	if err != nil {
		return "", err
	}
	username, err := d.username()
	if err != nil {
		return "", err
	}
	p.Name = p.DisplayName(username)
	out, err := jsonx.MarshalIndent(p)
	return string(out), err
}

type PersonaDraft struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// ParsePersona reads an exported persona for the user to review.
func ParsePersona(exported string) (PersonaDraft, error) {
	if !jsontext.Value(exported).IsValid(jsontext.AllowInvalidUTF8(true), jsontext.AllowDuplicateNames(true)) {
		return PersonaDraft{}, errNotJSON
	}
	var source struct {
		Name        *string `json:"name"`
		Description string  `json:"description"`
	}
	if jsonx.Unmarshal([]byte(exported), &source) != nil || source.Name == nil {
		return PersonaDraft{}, errNotPersona
	}
	return PersonaDraft{Name: *source.Name, Description: source.Description}, nil
}
