package runbook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// The places of the first and of the last step on the start page.
const begins, ends = "1-set-the-variables", "4-hand-over-to-bootwright"

// fromProject has the programs that `dnf` often cannot install, for x86_64. Their versions are those of scripts/tools/helm/go.mod,
// and the checksums are those that the projects publish.
var fromProject = map[string]struct{ address, sum, unpack string }{
	"helm": {"https://get.helm.sh/helm-v3.19.4-linux-amd64.tar.gz", "759c656fbd9c11e6a47784ecbeac6ad1eb16a9e76d202e51163ab78504848862",
		"tar -xzf \"$folder/file\" -C \"$folder\" --strip-components=1 linux-amd64/helm"},
	"kubectl": {"https://dl.k8s.io/release/v1.34.2/bin/linux/amd64/kubectl", "9591f3d75e1581f3f7392e6ad119aab2f28ae7d6c6e083dc5d22469667f27253",
		"mv \"$folder/file\" \"$folder/kubectl\""},
}

// proof is the file for `bootwright context take`: the commit, and what the pages made of each unit.
const proof = "take.json"

// made is what the pages made of one unit.
type made struct {
	Commit  string            `json:"commit"` // of the runbook in which its page was begun
	Outputs in                `json:"outputs"`
	Objects map[string]string `json:"objects,omitempty"` // of an add-on, by step: a list in JSON
}

// take is the last step: Bootwright proves each unit and records it (RUNBOOK-3).
func (b *book) take(pages []*page) (*step, error) {
	units := map[string]*made{}
	for _, p := range pages {
		if p.ofOthers() {
			continue
		}
		unit := &made{quoted(p.begun), in{}, map[string]string{}}
		maps.Copy(unit.Outputs, b.hands.Record(p.unit.ID).Outputs)
		if units[p.unit.ID] = unit; p.unit.Run != nil {
			for _, s := range p.unit.Run.Addon.Flow {
				if name := b.objects(p.unit.Run, s); b.all[name] != nil {
					unit.Objects[s.Name] = quoted(name)
				}
			}
		}
		for _, one := range p.pushed { // also an engine pushes to a repository, which has a page of its own before
			to := units[one.to].Outputs
			commits, _ := to["commits"].([]any)
			maps.Copy(to, in{"commit": one.commit, "commits": append(commits, one.commit), "address": quoted(b.prefix(one.to) + "_ADDRESS")})
		}
	}
	var text bytes.Buffer
	write := json.NewEncoder(&text)
	write.SetEscapeHTML(false)
	write.SetIndent("", "  ")
	if err := write.Encode(in{"commit": "${COMMIT}", "units": units}); err != nil {
		return nil, err
	}
	s := &step{Files: map[string]string{proof: text.String()}, // `taken` ends this runbook: see runbook_fits
		Run: "bootwright context take --context \"$CONTEXT\" --from \"$FILES/" + proof + "\" --yes\n" +
			"rm -rf -- \"$WORK/media\"\necho taken > \"$WORK/commit\"\nfind \"$WORK\" -mindepth 1 -maxdepth 1 ! -name commit -exec rm -rf -- {} +"}
	if err := b.uses(s, "", maps.Clone(b.all)); err != nil {
		return nil, err
	}
	return s, nil
}

// start writes the start page. Its first block is the only place with values (RUNBOOK-37).
func (b *book) start(pages []*page, last *step) []byte {
	block, programs, secrets := b.block(pages, last)
	var byHand []string
	for _, p := range pages {
		if slices.ContainsFunc(p.steps, func(s *step) bool { return s.Run == "" }) {
			byHand = append(byHand, link(p))
		}
	}

	var t strings.Builder
	t.WriteString(`# Runbook

With these pages you build by hand what the input files declare. You need to know nothing about the platform: paste the
commands in their order, and press Enter after each paste. At the end you have the platform that ` + "`bootwright apply`" + `
builds. Only its ids, passwords, keys and times are others, and ` + "`bootwright`" + ` has no log of your work.

> **Use this runbook or ` + "`bootwright apply`" + `, never both.** Until the last step, run no command of ` + "`bootwright`" + ` that is
> not on these pages: it can break an install. Only one person follows them, one page after the other.

> **These pages are new.** Those for machines, their system, a storage cluster, and a Kubernetes cluster of one node with some
> add-ons were followed only on virtual machines. The others only ran in tests, against made-up products. None was followed on
> physical hosts. So read each block before you paste it, and follow the pages first where no data can get lost.

## What you need

- A terminal with bash on the computer where Bootwright is installed, in the folder of this file. Your account can use
  ` + "`sudo`" + ` there.
`)
	fmt.Fprintf(&t, "- These programs: `%s`.", strings.Join(programs, "`, `"))
	if added := b.added(programs); len(added) > 0 {
		fmt.Fprintf(&t, " Of these, `bootwright controller install` installs `%s`.", strings.Join(added, "`, `"))
	}
	t.WriteString(" Step 1 names those that are missing. Install them, for\n  example with `sudo dnf install`, then paste its block again.\n")
	missing := ""
	if len(secrets) > 0 {
		missing = " Before step 2, all\nsecrets are missing."
		t.WriteString("- The passwords, keys and certificates that step 2 names.\n")
	}
	if len(byHand) > 0 { // RUNBOOK-15
		fmt.Fprintf(&t, "- Time beside the hardware: %s have work by hand.\n", strings.Join(byHand, ", "))
	}
	fmt.Fprintf(&t, `
## 1. Set the variables

Paste this block first, and again in each new terminal. It ends with `+"`ready`"+`, or says what is missing.%s

`+"```sh\n%s```\n", missing, block)
	if extra := slices.DeleteFunc(slices.Clone(programs), func(name string) bool { return fromProject[name].address == "" }); len(extra) > 0 {
		fmt.Fprintf(&t, "\nIs `%s` missing? Your distribution may not have it. This block gets only what is missing, in the version that fits\n"+
			"these pages, and compares its checksum. When the proxy of this computer asks for a login, do step 2 before. Then paste the\n"+
			"block above again.\n\n```sh\n%s```\n", strings.Join(extra, "` or `"), fetches(extra))
	}
	if len(secrets) > 0 {
		fmt.Fprintf(&t, `
## 2. Give each secret its value

Do this only once, before the first page. Bootwright asks for what you can type, and keeps all values encrypted. The name
after `+"`--from-file`"+` stands for a file of yours: write its path there before you paste. Then paste the block of step 1 again.

`+"```sh\n(\nset -e\n%s\necho ok\n)\n```\n", strings.Join(secrets, "\n"))
	} else {
		t.WriteString("\n## 2. Give each secret its value\n\nThere is nothing to do: no page needs a secret.\n")
	}
	t.WriteString(`
## 3. Follow the pages

| Number | Page | What it does |
| --- | --- | --- |
`)
	for _, p := range pages {
		fmt.Fprintf(&t, "| %d | %s | %s |\n", p.number, link(p), p.does)
	}
	t.WriteString(`
**A block stopped?** It says why. When it does not say what to do, correct the cause and paste the same block again. A
block first looks at what is there already. Ctrl+C stops a block before its next command.

**You closed the terminal?** Open a new one, paste the block of step 1, and go on at the block where you stopped.

**The input files changed?** Go on with this runbook, up to its last step. Then ` + "`bootwright apply`" + ` builds what is new.
Only when you have built nothing yet, or have removed everything again, write a new runbook, and begin with that one. The
new runbook then replaces the secrets that these pages stored.

**A page cannot end, because the input files are wrong?** You can keep what the finished pages made:

1. Correct the files in the input repository, not the block of step 1, and commit them.
2. Remove by hand what the stopped page made with the wrong value. If you do not know how, ask somebody who knows this
   product. If you leave it there, the page takes it as its own and goes on, but does not correct every value in it. If the
   wrong value was a name, the old thing stays beside the new one, or a block says that it belongs to somebody else.
3. Did a finished page use the wrong value too? Remove by hand also what that page made, and what later pages built on it.
4. Write a new runbook with ` + "`bootwright runbook --context \"$CONTEXT\" --to ../runbook-2`" + `. Go to its folder, and paste its block
   of step 1. It stops, and shows a line that keeps what the finished pages made. Paste this line, and the block again.
5. Follow the pages of points 2 and 3 again, each one from its first block. Then go on. The last step compares the files of
   both runbooks. It refuses a page that you forgot, and names what changed.

**Never start a machine from its install medium again after its installer has ended.** That installs it anew, and the
data on its disks is lost. The blocks stop before this happens, and show a line that lets them go on. Paste that line only
when you know that the installer never ran, or that it failed.

**An installer failed, or never ran?** Correct the cause, turn the machine off, and begin its page again.
`)
	fmt.Fprintf(&t, `
## 4. Hand over to Bootwright

This is the last step. Bootwright looks at everything that you built, and notes each finished part. It changes nothing on
the platform. From then on the commands of `+"`bootwright`"+` know it, for example `+"`apply`"+` and `+"`destroy`"+`. This runbook is done
then, and its blocks do nothing any more.

Does the input repository have a newer commit than this runbook? This command lists them:
`+"`git -C \"$REPOSITORY\" log --oneline \"$COMMIT..\"`"+`. If it does, go to its folder first, check out the one of this
runbook with `+"`git checkout \"$COMMIT\"`"+`, and come back to this folder. When the block below says `+"`ok`"+`, go back to your
branch there, for example with `+"`git switch main`"+`.

`+"```sh\n%s```\n", last.block("."))
	return []byte(t.String())
}

// fetches gives the block that gets those of these programs that are missing.
func fetches(programs []string) string {
	text := "(\nset -e\nbegin\nfolder=$(mktemp -d /var/tmp/programs.XXXXXX)\nfinally rm -rf -- \"$folder\"\n"
	for _, name := range programs {
		one := fromProject[name]
		text += fmt.Sprintf("if ! command -v %s > /dev/null; then\n  curl --fail --silent --show-error --location --output \"$folder/file\" \\\n    %s\n"+
			"  echo \"%s  $folder/file\" | sha256sum --check --quiet\n  %s\n"+
			"  sudo install -m 0755 \"$folder/%s\" /usr/local/bin/%s\nfi\n", name, one.address, one.sum, one.unpack, name, name)
	}
	return text + ")\n"
}

// added gives those of the programs that `controller install` puts on this computer (CONTROLLER-77).
func (b *book) added(programs []string) []string {
	known := []string{"git", "gpg", "ssh"}
	for _, extension := range b.Model.Definitions.Extensions {
		for _, one := range extension.Implementations {
			for _, tool := range one.Tools {
				if tool.Package != "" {
					known = append(known, tool.Name)
				}
			}
		}
	}
	return slices.DeleteFunc(slices.Clone(programs), func(name string) bool { return !slices.Contains(known, name) })
}
