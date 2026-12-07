package lifecycle

// DetailRefusal renders a named refusal using bounded adapter detail when present.
type DetailRefusal struct {
	Render func(detail string) error
}

func (r DetailRefusal) Error() string                  { return r.Render("").Error() }
func (r DetailRefusal) Unwrap() error                  { return r.Render("") }
func (r DetailRefusal) WithDetail(detail string) error { return r.Render(detail) }
