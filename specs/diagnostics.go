// Package specs exposes the operator diagnostics from the owning rules.
package specs

import (
	"embed"
	"fmt"
	"io/fs"
	"strings"
	"sync"
)

//go:embed */*.md
var documents embed.FS

type Diagnostic struct {
	Code   string `json:"code"`
	Class  string `json:"class"`
	When   string `json:"when"`
	Action string `json:"action"`
}

var load = sync.OnceValues(func() (map[string]Diagnostic, error) {
	paths, err := fs.Glob(documents, "*/*.md")
	if err != nil {
		return nil, err
	}
	result := map[string]Diagnostic{}
	for _, path := range paths {
		data, err := documents.ReadFile(path)
		if err != nil {
			return nil, err
		}
		_, section, ok := strings.Cut(string(data), "\n## Diagnostics\n")
		if !ok {
			continue
		}
		section, _, _ = strings.Cut(section, "\n## ")
		for line := range strings.SplitSeq(section, "\n") {
			if !strings.HasPrefix(line, "| `") {
				continue
			}
			parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(line, "| "), " |"), " | ")
			if len(parts) != 4 {
				return nil, fmt.Errorf("invalid diagnostics table in %s", path)
			}
			code := strings.Trim(parts[0], "`")
			if _, ok := result[code]; ok {
				return nil, fmt.Errorf("duplicate diagnostic %s", code)
			}
			result[code] = Diagnostic{code, parts[1], parts[2], parts[3]}
		}
	}
	return result, nil
})

func Explain(code string) (Diagnostic, error) {
	rows, err := load()
	return rows[code], err
}
