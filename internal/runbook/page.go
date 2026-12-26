package runbook

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/plan"
)

// page is the work on the page of one unit.
type page struct {
	*book
	ctx      context.Context
	unit     *plan.Unit
	hand     build.Hand
	number   int
	does     string // in one sentence, for who does not know this kind
	steps    []*step
	programs []string // that it needs
	begun    string   // the variable with the commit of the runbook with which a person began it
	pushed   []push   // what it brought to Git
	failed   error    // the first problem: after it, nothing is added any more
}

// push is a commit that a page brought to a GitRepository.
type push struct{ to, commit string }

// name is that of its file without `.md`, and that of the folder with its files.
func (p *page) name() string {
	return fmt.Sprintf("%0*d-%s-%s", max(2, len(strconv.Itoa(len(p.pages)))), p.number, p.unit.Object.Kind.Name, short(p.unit.ID))
}

// title names the unit for a person.
func (p *page) title() string {
	title := p.unit.Object.Kind.Name + " " + p.unit.Object.Name
	if p.unit.Target != nil {
		title += " on " + p.unit.Target.Name
	}
	return title
}

// do adds an instruction of the core, with the programs that it needs. It gives nil when the page has a problem.
func (p *page) do(s step, programs ...string) *step {
	if p.failed != nil {
		for _, name := range s.Makes { // the pages behind it use them
			p.declare(variable{name: name, of: p.unit.ID})
		}
		return nil
	}
	if err := p.put(&s, p.unit.ID, nil); err != nil {
		p.failed = err
		return nil
	}
	p.programs = append(p.programs, programs...)
	return &s
}

func (p *page) fail(err error) {
	if p.failed == nil {
		p.failed = err
	}
}

func link(p *page) string { return "[" + p.title() + "](" + p.name() + ".md)" }

// ofOthers says whether the page is about a cluster that others run. It is no unit, and gets no record.
func (p *page) ofOthers() bool { return p.unit.Target == nil && !p.unit.Object.Built() }

// dated lets the first block keep the commit of the input files. A person can go on with the runbook of another commit, and
// then the last step compares both (RUNBOOK-46).
func (p *page) dated() {
	p.begun = "COMMIT" // work by hand alone keeps nothing
	if i := slices.IndexFunc(p.steps, func(s *step) bool { return s.Run != "" }); i >= 0 && !p.ofOthers() {
		p.begun = p.add(variable{name: p.prefix(p.unit.ID) + "_INPUT", of: p.unit.ID})
		p.steps[i].begun = p.begun
	}
}

// write adds the page with its files to the book. next is the page that comes after it.
func (p *page) write(files map[string][]byte, next *page) {
	var t strings.Builder
	fmt.Fprintf(&t, "# %s\n\n%s\n\n", p.title(), p.does)
	var before []string
	for _, id := range slices.Concat(p.unit.Needs, p.unit.After) {
		if other := p.pages[id]; other != nil {
			before = append(before, link(other))
		}
	}
	if slices.Sort(before); len(before) > 0 {
		fmt.Fprintf(&t, "It needs: %s.\n\n", strings.Join(slices.Compact(before), ", "))
	}
	t.WriteString("Paste one whole block, press Enter, and wait. Go on with the next one when it ends with `ok`. In a new terminal, first\n" +
		"paste the block of [step 1](README.md#" + begins + ") of the start page.\n")
	for i, s := range p.steps {
		fmt.Fprintf(&t, "\n## %d. %s\n", i+1, s.Title)
		if s.About != "" {
			fmt.Fprintf(&t, "\n%s\n", s.About)
		}
		if s.Loses != "" { // RUNBOOK-13
			fmt.Fprintf(&t, "\n> **Careful.** %s\n", s.Loses)
		}
		if s.Run == "" { // RUNBOOK-15
			t.WriteString("\nThis is work by hand. Go on when it is done.\n")
			continue
		}
		folder := fmt.Sprintf("%s/%d", p.name(), i+1)
		fmt.Fprintf(&t, "\n```sh\n%s```\n", s.block(folder))
		if len(s.copies)+len(s.Files) > 0 {
			fmt.Fprintf(&t, "\nIts files are in the folder [%s](%[1]s).\n", folder)
		}
		for name, data := range s.copies {
			files[folder+"/"+name] = data
		}
		for name, text := range s.Files {
			files[folder+"/"+name] = []byte(text)
		}
	}
	to := "the [last step](README.md#" + ends + ") of the start page"
	if next != nil {
		to = link(next)
	}
	fmt.Fprintf(&t, "\nThis page is done. Go on with %s.\n", to)
	files[p.name()+".md"] = []byte(t.String())
}

// block gives what a person pastes. folder holds its files.
func (s *step) block(folder string) string {
	lines := []string{"(", "set -e"} // a terminal without the functions stops at `begin`
	add := func(words ...string) { lines = append(lines, wrapped(words...)) }
	add(append([]string{"begin"}, s.needs...)...)
	if len(s.unless) > 0 {
		add(append([]string{"unstarted"}, s.unless...)...)
	}
	if s.begun != "" {
		lines = append(lines, s.begun+"=$COMMIT", "keep "+s.begun)
	}
	if len(s.copies)+len(s.Files) > 0 {
		words := []string{"fill", shell(folder)}
		for _, name := range slices.Sorted(maps.Keys(s.Files)) {
			if inText.MatchString(s.Files[name]) {
				words = append(words, shell(name))
			}
		}
		add(words...)
	}
	lines = append(lines, "", strings.Trim(s.Run, "\n"))
	if len(s.Makes) > 0 {
		lines = append(lines, "")
		add(append([]string{"keep"}, s.Makes...)...)
	}
	return strings.Join(lines, "\n") + "\n)\n"
}

// wrapped joins the words of a command, in lines that fit on a page. The first word can have spaces before it.
func wrapped(words ...string) string {
	text, length := words[0], len(words[0])
	further := strings.Repeat(" ", length-len(strings.TrimLeft(words[0], " "))+1)
	for _, word := range words[1:] {
		if length+len(word) > 100 {
			text, length = text+" \\\n"+further, len(further)
		}
		text, length = text+" "+word, length+1+len(word)
	}
	return text
}

// shell gives a text as one word for bash.
func shell(text string) string {
	if text != "" && strings.Trim(text, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789@%+=:,./_-") == "" {
		return text
	}
	if strings.ContainsFunc(text, func(r rune) bool { return r < ' ' && r != '\n' || r == 0x7f }) { // a terminal would take it as a key
		var b strings.Builder
		for _, r := range text {
			switch {
			case r == '\'' || r == '\\':
				b.WriteString(`\` + string(r))
			case r < ' ' || r == 0x7f:
				fmt.Fprintf(&b, `\%03o`, r)
			default:
				b.WriteRune(r)
			}
		}
		return "$'" + b.String() + "'"
	}
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

// quote gives a text with variables between double quotes.
func quote(text string) string { return `"` + text + `"` }
