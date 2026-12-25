package input

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/fail"
)

// TestRandomDamage takes lines out of the valid input and puts others in. Whatever comes, there is no panic, and an
// error names a file.
//
// Proves: INPUT-7, INPUT-8
func TestRandomDamage(t *testing.T) {
	const rounds = 250
	set := build(t, nil)
	valid := platform(t)
	var names, lines []string
	for name, file := range valid {
		if strings.HasPrefix(name, "input-files/") {
			names = append(names, name)
			lines = append(lines, strings.Split(string(file.Data), "\n")...)
		}
	}
	slices.Sort(names)
	slices.Sort(lines)
	r := rand.New(rand.NewPCG(1, 2))
	loaded := 0
	for range rounds {
		damaged := platform(t)
		for range 1 + r.IntN(3) {
			name := names[r.IntN(len(names))]
			if r.IntN(8) == 0 {
				delete(damaged, name)
				continue
			}
			if damaged[name] == nil {
				continue
			}
			text := strings.Split(string(damaged[name].Data), "\n")
			i := r.IntN(len(text))
			switch r.IntN(4) {
			case 0:
				text = slices.Delete(text, i, i+1)
			case 1:
				text[i] = lines[r.IntN(len(lines))]
			case 2:
				if key, _, ok := strings.Cut(text[i], ":"); ok {
					text[i] = key + []string{": 7", ": x", ": []", ": {}", ": \"\"", ":", ": true"}[r.IntN(7)]
				}
			case 3: // a block with everything below it
				depth := len(text[i]) - len(strings.TrimLeft(text[i], " "))
				end := i + 1
				for end < len(text) && (text[end] == "" || strings.HasPrefix(text[end], strings.Repeat(" ", depth+1))) {
					end++
				}
				text = slices.Delete(text, i, end)
			}
			damaged[name].Data = []byte(strings.Join(text, "\n"))
		}
		_, err := Load(damaged, set)
		if err == nil {
			loaded++
		}
		for _, e := range fail.All(err) {
			var known *fail.Error
			if !errors.As(error(e), &known) || e.File == "" || !fs.ValidPath(e.File) {
				t.Fatalf("no place: %+v", e)
			}
		}
	}
	if loaded == 0 || loaded == rounds {
		t.Errorf("%d of %d inputs are valid", loaded, rounds)
	}
}

// TestNoLeak puts a password where it does not belong: under a wrong name beside every field, and in place of every
// name of a Secret. No finding repeats it.
//
// Proves: INPUT-7
func TestNoLeak(t *testing.T) {
	const password = "hunter2-hunter2"
	set := build(t, nil)
	for name, file := range platform(t) {
		if !strings.HasPrefix(name, "input-files/") {
			continue
		}
		lines := strings.Split(string(file.Data), "\n")
		for i, line := range lines {
			key, value, ok := strings.Cut(line, ": ")
			if !ok || strings.HasPrefix(line, "kind") || strings.HasPrefix(line, "apiVersion") {
				continue
			}
			field := strings.TrimLeft(key, " -")
			changed := []string{key[:len(key)-len(field)] + "pasword: " + password}
			if secret := strings.Contains(field, "ecret") || strings.Contains(field, "redentials") || strings.HasSuffix(field, "KeyRef") ||
				strings.HasSuffix(field, "TokenRef") || field == "issuerRef" || field == "trustBundleRef" || field == "certificate"; secret && value != "" {
				changed = append(changed, key+": "+password)
			}
			for _, line := range changed {
				all := platform(t)
				text := slices.Clone(lines)
				text[i] = line
				all[name].Data = []byte(strings.Join(text, "\n"))
				_, err := Load(all, set)
				for _, e := range fail.All(err) {
					if strings.Contains(fmt.Sprintf("%+v", *e), password) {
						t.Errorf("%s:%d: %+v", name, i+1, *e)
					}
				}
			}
		}
	}
}
