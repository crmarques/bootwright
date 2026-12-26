// Package call runs one operation of an extension, or one program of an add-on, in its own process (specs/core/calls.md).
// It knows no object, no interface and no record: the caller says what the module gets and what it may give.
//
// # A call
//
//	files, err := call.Unpack(bootwright.Files, "/var/lib/bootwright/runtime")
//	place := &call.Place{Context: "platform", Files: files, Private: "/run/bootwright/platform", Large: large}
//	err = place.CleanUp() // what a command left that was killed
//
//	result, err := place.Run(ctx, &call.Call{
//		Unit:      "Machine/store-01",
//		Mark:      mark,
//		Operation: call.Operation{Name: "start", Outputs: []call.Output{{Name: "medium", Optional: true}, {Name: "started", Optional: true}}},
//		Modules:   []call.Module{{Folder: "extensions/demo", File: "MachineProvider/main.py"}},
//		Object:    object,
//		Record:    record, // plain values, and secret ones as call.Private
//		Secrets:   secrets,
//		Limit:     30 * time.Minute,
//		Step:      show,
//		Note:      func(code, message string) { remember(code, message) }, // shown again at the end
//		Keep:      func(outputs map[string]any) error { return save(outputs) },
//		Log:       file, // from store.Logs
//	})
//
// # What the module sees
//
// The core and runtime/launcher.py agree on these files in one private folder in memory:
//
//	request.json   what the module gets (apis/core/interfaces/call.yaml)
//	launch.json    `files`: the modules, best first; `folders`: from where each can import
//	secrets/       one file for each value that the core gives. The request has only its path.
//	private/       files with secret values that the module makes
//	result.json    how it ended
//
// Events come as lines of JSON on standard output. After one with `output`, the module waits until it reads the line
// `saved`. The core writes it when Keep has returned without an error. So no effect comes before its record. When Keep
// fails, or when the core dies, the module goes no further. It does not wait after `step` and `note`.
//
// # The end
//
// When Run returns, no process of the call runs any more and its folders are gone. Only a folder in which the module
// left something mounted stays, and CleanUp names it. Processes are found by a cgroup of their own and by a mark in their
// environment, so also those that lost their parent or started a session. Where no cgroup can be made, only the mark, the
// session and the parents count: see group.
//
// # What the operator sees
//
// The module and the helpers give whole texts. Only here the secret values are replaced, and only after that a text gets
// joined and cut: a step has up to 200 characters, a note or a message 1000, and a detail its last 20 lines. The log has
// all of it.
//
// A module ends early on SIGTERM and has 30 seconds to clean up. It gets this signal also when the core is killed. What
// it leaves then, CleanUp of the next command ends and removes.
package call
