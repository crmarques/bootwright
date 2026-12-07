package docs_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var documentedBinary = regexp.MustCompile(`(?:^|[ \t('` + "`" + `])(?:bootwright|(?:\./)?bin/bootwright|"\$BW"|\$BW)[ \t]+`)
var documentedWord = regexp.MustCompile(`^(?:"[^"\\]*(?:\\.[^"\\]*)*"|'[^']*'|[^ \t"';|&#` + "`" + `]+)`)

func nextDocumentedWord(line string) (string, string) {
	line = strings.TrimLeft(line, " \t")
	word := documentedWord.FindString(line)
	return word, line[len(word):]
}

func documentedFlagTakesValue(word string) bool {
	switch word {
	case "-o", "-f", "--output", "--context", "--color", "--progress", "--detail", "--width", "--ssh-user", "--ssh-id-file":
		return true
	}
	return false
}

func documentedFlagsBeforeCommand(line string, commands map[string]bool) bool {
	for _, match := range documentedBinary.FindAllStringIndex(line, -1) {
		var command string
		var sawFlag bool
		for word, rest := nextDocumentedWord(line[match[1]:]); word != "" && word != "--"; word, rest = nextDocumentedWord(rest) {
			if strings.HasPrefix(word, "-") && word != "-" {
				sawFlag = true
				if documentedFlagTakesValue(word) {
					_, rest = nextDocumentedWord(rest)
				}
				continue
			}
			next := strings.TrimSpace(command + " " + word)
			if !commands[next] {
				break
			}
			if sawFlag {
				return true
			}
			command = next
			if command == "help" {
				command = ""
			}
		}
	}
	return false
}

func documentedCommandPaths(commands map[string]catalogCommand) map[string]bool {
	paths := map[string]bool{}
	for name := range commands {
		for prefix := name; ; {
			paths[prefix] = true
			space := strings.LastIndexByte(prefix, ' ')
			if space < 0 {
				break
			}
			prefix = prefix[:space]
		}
	}
	return paths
}

func TestDocsNoTrackedCommandPutsAFlagFirst(t *testing.T) {
	root := filepath.Join("..", "..")
	files, err := gitListing(root, "ls-files", "-z", "--", "README.md", ".agents", "docs", "e2e", "examples", "scripts", "specs", ":!examples/wip/**")
	if err != nil {
		t.Fatal(err)
	}
	commands := documentedCommandPaths(catalogCommands(t))
	for _, file := range files {
		switch filepath.Ext(file) {
		case ".md", ".sh", ".yaml", ".yml":
		default:
			continue
		}
		content, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			t.Fatal(err)
		}
		for line, text := range strings.Split(string(content), "\n") {
			if documentedFlagsBeforeCommand(text, commands) {
				t.Errorf("%s:%d places a flag before the Bootwright command path is complete", file, line+1)
			}
		}
	}
}

func TestDocsFlagFirstCheckDistinguishesRootFlagsFromCommands(t *testing.T) {
	commands := documentedCommandPaths(map[string]catalogCommand{
		"apply": {}, "destroy": {}, "help": {}, "machine list": {}, "machine exec": {}, "secret encryption rotate": {},
	})
	for _, tc := range []struct {
		line string
		want bool
	}{
		{`Run ` + "`" + `bootwright --context "sample lab" apply` + "`" + `.`, true},
		{`"$BW" -ojson machine list`, true},
		{`./bin/bootwright -h destroy`, true},
		{`bin/bootwright --yes destroy`, true},
		{`bootwright machine --context "sample lab" list`, true},
		{`./bin/bootwright secret encryption -o json rotate`, true},
		{`bootwright help machine -o json list`, true},
		{`bootwright --context destroy`, false},
		{`./bin/bootwright --help`, false},
		{`./bin/bootwright --help; apply`, false},
		{`otherbootwright --output=json destroy`, false},
		{`bootwright machine list --output json`, false},
		{`./bin/bootwright secret encryption rotate -o json`, false},
		{`bootwright machine exec --name sample -- echo --output json`, false},
	} {
		if got := documentedFlagsBeforeCommand(tc.line, commands); got != tc.want {
			t.Errorf("%q flag-first = %t, want %t", tc.line, got, tc.want)
		}
	}
}
