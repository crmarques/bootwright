package lifecycle

// DetailRefusal renders a named adapter refusal with bounded detail. Without
// a detail, Render describes what is known from the request and the reason.
type DetailRefusal struct {
	Render func(detail string) error
}

func (r DetailRefusal) Error() string                  { return r.Render("").Error() }
func (r DetailRefusal) Unwrap() error                  { return r.Render("") }
func (r DetailRefusal) WithDetail(detail string) error { return r.Render(detail) }
