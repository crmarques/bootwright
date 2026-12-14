package specs

import (
	"strings"
	"sync"
)

// Command describes the published forms of a command for display only.
// Authorization and argument validation never depend on Markdown.
type Command struct {
	Forms []string
	Mark  string
}

var commandTable = sync.OnceValue(func() map[string]Command {
	rows := map[string]Command{}
	data, _ := documents.ReadFile("cli/commands.md")
	for line := range strings.SplitSeq(string(data), "\n") {
		cols := strings.Split(line, " | ")
		if len(cols) != 4 || !strings.HasPrefix(line, "| `") {
			continue
		}
		form := strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(cols[0], "| `"), "`"), "\\|", "|")
		var names []string
		for word := range strings.SplitSeq(form, " ") {
			if word == "" || strings.ContainsRune("-[(", rune(word[0])) {
				break
			}
			names = append(names, word)
		}
		path := strings.Join(names, " ")
		row := rows[path]
		row.Forms = append(row.Forms, form)
		mark := strings.ReplaceAll(cols[2], "`", "")
		if row.Mark != "" && row.Mark != mark {
			mark = row.Mark + ", " + mark
		}
		row.Mark = mark
		rows[path] = row
	}
	return rows
})

func CommandHelp(path string) Command { return commandTable()[path] }
