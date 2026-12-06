package config

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// MetaFileName is the optional companion metadata file of a service folder.
const MetaFileName = "sda.yaml"

// DefaultEndpointName is the name of an endpoint that does not set one.
const DefaultEndpointName = "default"

// Meta is a service's sda.yaml. Member defaults (primary, entry,
// connect[].member, endpoints[].member) depend on the compose model and are
// filled in by Resolve.
type Meta struct {
	Name        string     `mapstructure:"name"`
	Description string     `mapstructure:"description"`
	Category    string     `mapstructure:"category"`
	Primary     string     `mapstructure:"primary"`
	Entry       []string   `mapstructure:"entry"`
	Connect     []Connect  `mapstructure:"connect"`
	Endpoints   []Endpoint `mapstructure:"endpoints"`
	// PortConflict overrides the global portConflict for this service;
	// empty inherits it.
	PortConflict string `mapstructure:"portConflict"`
}

// Connect says how `sda connect` reaches one member.
type Connect struct {
	Member string `mapstructure:"member"`
	// CLI is a template for a command run in the member's container.
	CLI string `mapstructure:"cli"`
	// Web is a template for a URL opened in the browser.
	Web string `mapstructure:"web"`
}

// Endpoint is a named connection string / URL; the first one is the primary.
type Endpoint struct {
	Name   string `mapstructure:"name"`
	Member string `mapstructure:"member"`
	URL    string `mapstructure:"url"`
}

var categoryRe = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// ParseMeta decodes a service's sda.yaml and applies the defaults that do not
// depend on the compose model: name (the folder name) and endpoint names. The
// second result lists unknown keys.
func ParseMeta(data []byte, folder string) (Meta, []string, error) {
	var m Meta
	unknown, err := decodeYAML(data, &m)
	if err != nil {
		return Meta{}, nil, err
	}
	m.applyStaticDefaults(folder)
	return m, unknown, nil
}

// DefaultMeta is the metadata of a service without sda.yaml.
func DefaultMeta(folder string) Meta {
	var m Meta
	m.applyStaticDefaults(folder)
	return m
}

func (m *Meta) applyStaticDefaults(folder string) {
	if m.Name == "" {
		m.Name = folder
	}
	for i := range m.Endpoints {
		if m.Endpoints[i].Name == "" {
			m.Endpoints[i].Name = DefaultEndpointName
		}
	}
}

// Validate checks the rules that need no compose model.
func (m Meta) Validate() error {
	var errs []error
	if strings.ContainsAny(m.Description, "\r\n") {
		errs = append(errs, errors.New("description must be one line"))
	}
	if m.PortConflict != "" && !slices.Contains(PortConflictStrategies, m.PortConflict) {
		errs = append(errs, fmt.Errorf("portConflict '%s' is invalid: use one of %v", m.PortConflict, PortConflictStrategies))
	}
	if m.Category != "" && !categoryRe.MatchString(m.Category) {
		errs = append(errs, fmt.Errorf("category '%s' must be a lower-case word", m.Category))
	}
	for i, c := range m.Connect {
		if c.CLI == "" && c.Web == "" {
			errs = append(errs, fmt.Errorf("connect[%d]: set cli, web or both", i))
		}
	}
	seen := map[string]bool{}
	for i, e := range m.Endpoints {
		if e.URL == "" {
			errs = append(errs, fmt.Errorf("endpoints[%d] (%s): url is required", i, e.Name))
		}
		if seen[e.Name] {
			errs = append(errs, fmt.Errorf("endpoints[%d]: name '%s' is used more than once", i, e.Name))
		}
		seen[e.Name] = true
	}
	return errors.Join(errs...)
}

// Resolve fills the member defaults from the compose model's member names
// and checks that every referenced member exists:
//
//   - primary: the sole member; required when there are several
//   - entry: [primary], and primary is added when missing
//   - connect[].member, endpoints[].member: primary
//
// At most one connect item per member is allowed.
func (m *Meta) Resolve(members []string) error {
	if m.Primary == "" {
		switch len(members) {
		case 0:
			return errors.New("the compose file defines no services")
		case 1:
			m.Primary = members[0]
		default:
			return fmt.Errorf("the stack has %d members (%s): set primary in %s", len(members), strings.Join(members, ", "), MetaFileName)
		}
	}

	var errs []error
	check := func(field, member string) {
		if !slices.Contains(members, member) {
			errs = append(errs, fmt.Errorf("%s: '%s' is not a service in the compose file (have %s)", field, member, strings.Join(members, ", ")))
		}
	}
	check("primary", m.Primary)
	// An unknown primary is reported once, above: it is not added to entry
	// and not checked again where it is only the default member.
	primaryOK := slices.Contains(members, m.Primary)
	checkDefaulted := func(field, member string, defaulted bool) {
		if !defaulted || primaryOK {
			check(field, member)
		}
	}

	// entry items keep the indices of the user's file.
	for i, e := range m.Entry {
		check(fmt.Sprintf("entry[%d]", i), e)
	}
	if primaryOK && !slices.Contains(m.Entry, m.Primary) {
		m.Entry = append([]string{m.Primary}, m.Entry...)
	}

	connected := map[string]bool{}
	for i := range m.Connect {
		c := &m.Connect[i]
		defaulted := c.Member == ""
		if defaulted {
			c.Member = m.Primary
		}
		checkDefaulted(fmt.Sprintf("connect[%d].member", i), c.Member, defaulted)
		if connected[c.Member] {
			errs = append(errs, fmt.Errorf("connect[%d]: member '%s' has more than one connect item", i, c.Member))
		}
		connected[c.Member] = true
	}
	for i := range m.Endpoints {
		e := &m.Endpoints[i]
		defaulted := e.Member == ""
		if defaulted {
			e.Member = m.Primary
		}
		checkDefaulted(fmt.Sprintf("endpoints[%d].member", i), e.Member, defaulted)
	}
	return errors.Join(errs...)
}

// PortConflictOr returns the service's portConflict strategy, or global when
// the service does not set one.
func (m Meta) PortConflictOr(global string) string {
	if m.PortConflict != "" {
		return m.PortConflict
	}
	return global
}

// IsEntry reports whether member joins the shared network. Valid after Resolve.
func (m Meta) IsEntry(member string) bool {
	return slices.Contains(m.Entry, member)
}

// ConnectFor returns the connect item of member, or nil.
func (m Meta) ConnectFor(member string) *Connect {
	for i := range m.Connect {
		if m.Connect[i].Member == member {
			return &m.Connect[i]
		}
	}
	return nil
}

// Endpoint returns the endpoint called name, or the primary (first) one when
// name is empty. Nil when there is none.
func (m Meta) Endpoint(name string) *Endpoint {
	if len(m.Endpoints) == 0 {
		return nil
	}
	if name == "" {
		return &m.Endpoints[0]
	}
	for i := range m.Endpoints {
		if m.Endpoints[i].Name == name {
			return &m.Endpoints[i]
		}
	}
	return nil
}
