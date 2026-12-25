// Package definition reads the files that define kinds, interfaces, extensions and add-ons, and checks values
// with their schemas. The language of these files is in specs/api/definitions.md.
//
//	set, err := definition.Load(bootwright.Files, os.DirFS(repository)) // the second one brings own add-ons, or is nil
//
// A definition of the build that is wrong gives an error with the code `internal`, or `addons.invalid` for an
// add-on. A wrong add-on of the operator gives no error: look at its Problems before you use it.
//
// # What to look up
//
//	set.Kinds["StoragePool"].Built                                       // is an object a unit of work?
//	set.Interfaces["StorageObject"].Operation("create").Outputs          // the schema of each output
//	set.Extensions["demo"].Implementations["StorageObject"].Limits       // what a product has for an interface
//	set.Addons["ingress"].Flow                                           // the steps of an add-on
//
// An Implementation already holds what it takes over from the one that it extends, and its settings are those of both.
// Folders names where its files are, its own folder first.
//
// # Values and schemas
//
// Every function here works with plain values: map[string]any, []any, string, int64, float64, bool and nil. Decode
// gives them from JSON, for example from the result of a call:
//
//	value, err := definition.Decode(data)
//	for _, p := range set.Calls["Result"].Check("", value) { ... p.Path, p.Message ... }
//
// No message holds the value that does not fit, because it can be a password in the wrong place.
//
// Objects of input files come complete from the package input. It uses SchemaFor, Fill, Check and Walk, and nobody
// else needs them. For the lock, the record and `capture`:
//
//	form := schema.Canonical(spec)                    // lists with `x-key` become maps by key
//	definition.Digest(form)
//	definition.Differences("spec", recorded, form)    // each field with both values
//
// A record keeps the canonical form, so that a comparison needs no schema.
package definition
