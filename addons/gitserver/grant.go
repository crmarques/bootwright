package gitserver

import (
	"maps"
	"strconv"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

// Expired is returned when a saved controller grant is past its date.
var Expired = diagnostics.ErrExpiredValue.Twin()

// ControllerGrant is the reader or writer grant that an adapter saves for
// the controller. Expires is a UTC date. An adapter keeps either Token or
// Username and Password. Extra carries private evidence, such as a team,
// and survives a decode and encode unchanged.
type ControllerGrant struct {
	ID, Namespace int64
	Expires       time.Time
	Token         []byte
	Username      string
	Password      []byte
	Extra         map[string][]byte
}

// ReaderGrant is the per-project read grant. Expires is an RFC 3339 time.
// The controller binds Project and Identity after the adapter issues it.
type ReaderGrant struct {
	ID                int64
	Username          string
	Password          []byte
	Expires           time.Time
	Project, Identity string
	Extra             map[string][]byte
}

// A grant that decodes re-encodes to the same bytes: values that the
// canonical form would change are refused.
func DecodeControllerGrant(parts map[string][]byte) (ControllerGrant, error) {
	var g ControllerGrant
	d := decoder{parts: parts}
	g.ID = d.number("id")
	g.Namespace = d.number("namespace")
	g.Expires = d.time("expires", time.DateOnly)
	g.Token = d.bytes("token")
	g.Username = string(d.bytes("username"))
	g.Password = d.bytes("password")
	g.Extra = d.rest()
	if d.bad {
		return ControllerGrant{}, Refused
	}
	return g, nil
}

func (g ControllerGrant) Encode() map[string][]byte {
	e := encoder{out: maps.Clone(g.Extra)}
	e.number("id", g.ID)
	e.number("namespace", g.Namespace)
	e.time("expires", g.Expires, time.DateOnly)
	e.bytes("token", g.Token)
	e.bytes("username", []byte(g.Username))
	e.bytes("password", g.Password)
	return e.result()
}

// Expiry reports whether the grant should be renewed within 30 days.
func (g ControllerGrant) Expiry() (bool, error) {
	if g.Expires.IsZero() {
		return false, Refused
	}
	if !g.Expires.After(time.Now()) {
		return false, Expired
	}
	return time.Until(g.Expires) <= 30*24*time.Hour, nil
}

func DecodeReaderGrant(parts map[string][]byte) (ReaderGrant, error) {
	var g ReaderGrant
	d := decoder{parts: parts}
	g.ID = d.number("id")
	g.Username = string(d.bytes("username"))
	g.Password = d.bytes("password")
	g.Expires = d.time("expires", time.RFC3339)
	g.Project = string(d.bytes("project"))
	g.Identity = string(d.bytes("identity"))
	g.Extra = d.rest()
	if d.bad {
		return ReaderGrant{}, Refused
	}
	return g, nil
}

func (g ReaderGrant) Encode() map[string][]byte {
	e := encoder{out: maps.Clone(g.Extra)}
	e.number("id", g.ID)
	e.bytes("username", []byte(g.Username))
	e.bytes("password", g.Password)
	e.time("expires", g.Expires, time.RFC3339)
	e.bytes("project", []byte(g.Project))
	e.bytes("identity", []byte(g.Identity))
	return e.result()
}

type decoder struct {
	parts map[string][]byte
	seen  map[string]bool
	bad   bool
}

func (d *decoder) take(key string) ([]byte, bool) {
	v, ok := d.parts[key]
	if !ok {
		return nil, false
	}
	if d.seen == nil {
		d.seen = map[string]bool{}
	}
	d.seen[key] = true
	if len(v) == 0 {
		d.bad = true
		return nil, false
	}
	return v, true
}

func (d *decoder) bytes(key string) []byte {
	v, ok := d.take(key)
	if !ok {
		return nil
	}
	return append([]byte(nil), v...)
}

func (d *decoder) number(key string) int64 {
	v, ok := d.take(key)
	if !ok {
		return 0
	}
	n, err := strconv.ParseInt(string(v), 10, 64)
	if err != nil || n <= 0 || strconv.FormatInt(n, 10) != string(v) {
		d.bad = true
		return 0
	}
	return n
}

func (d *decoder) time(key, layout string) time.Time {
	v, ok := d.take(key)
	if !ok {
		return time.Time{}
	}
	t, err := time.Parse(layout, string(v))
	if err != nil || t.Format(layout) != string(v) {
		d.bad = true
		return time.Time{}
	}
	return t
}

func (d *decoder) rest() map[string][]byte {
	var extra map[string][]byte
	for key, v := range d.parts {
		if d.seen[key] {
			continue
		}
		if extra == nil {
			extra = map[string][]byte{}
		}
		extra[key] = append([]byte(nil), v...)
	}
	return extra
}

type encoder struct{ out map[string][]byte }

func (e *encoder) set(key string, v []byte) {
	if e.out == nil {
		e.out = map[string][]byte{}
	}
	e.out[key] = v
}

func (e *encoder) bytes(key string, v []byte) {
	if len(v) > 0 {
		e.set(key, append([]byte(nil), v...))
	}
}

func (e *encoder) number(key string, n int64) {
	if n != 0 {
		e.set(key, strconv.AppendInt(nil, n, 10))
	}
}

func (e *encoder) time(key string, t time.Time, layout string) {
	if !t.IsZero() {
		e.set(key, []byte(t.Format(layout)))
	}
}

func (e *encoder) result() map[string][]byte {
	if e.out == nil {
		return map[string][]byte{}
	}
	return e.out
}
