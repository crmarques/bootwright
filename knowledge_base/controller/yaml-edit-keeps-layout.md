# One changed value rewrites the whole YAML file

- **Rules:** CAPTURE-3, YAML-4
- **Source:** measured with `go.yaml.in/yaml/v3` 3.0.6 on about 1,500 files
- **Code on main-v3:** `internal/yamlformat`

Reading a file into `yaml.Node` and writing it with `yaml.Encoder` keeps the comments,
but drops the blank lines: only 34 of 1,501 files came back equal. The formatter of the
old code brought 117 of 128 input files back equal.

What works: change the bytes of the value in the original text at `Node.Line` and
`Node.Column`. The position was right for all 58,379 single values. Then:

- Change from the last place to the first, so that earlier positions stay valid.
- Columns count characters, not bytes.
- Read the result again and compare it with the wanted values before you write the file.
- Use the formatter only for a new file or a new block.
