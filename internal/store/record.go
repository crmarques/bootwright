package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/store/git"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// The states of a record (specs/lifecycle/build.md).
const (
	Working = "working"
	Failed  = "failed"
	Done    = "done"
)

// Record is what Bootwright knows of one unit. It never holds a secret value.
type Record struct {
	Format     int               `json:"format"` // Put fills it
	Unit       string            `json:"unit"`
	State      string            `json:"state"`
	Removing   bool              `json:"removing,omitempty"`  // its removal has begun, so nothing that is found finishes it
	Destroying bool              `json:"destroying,omitzero"` // it goes with `destroy`, by itself or with what it stands in
	Built      Source            `json:"built"`               // what the thing was built from
	Known      Source            `json:"known"`               // what `apply` compares with; empty means Built
	Owner      string            `json:"owner"`               // the mark that the thing carries
	Needs      []string          `json:"needs,omitempty"`     // the units that it needs, for the order of `destroy`
	Made       string            `json:"made,omitempty"`      // a random name: each new try has another one, and each time that it was connected again
	Uses       map[string]string `json:"uses,omitempty"`      // of each unit that it needs, its Made of the time when this one ended well, or was captured with it
	Facts      map[string]any    `json:"facts,omitempty"`     // what other units read from it; a number is a json.Number
	Outputs    map[string]any    `json:"outputs,omitempty"`   // what its calls gave, without secret values
	Secrets    []string          `json:"secrets,omitempty"`   // the names in the keyring of what it gave
	Steps      []string          `json:"steps,omitempty"`     // the steps of an add-on that ended well in the last try
	Objects    []Object          `json:"objects,omitempty"`   // what the steps of an add-on applied
	Error      *Failure          `json:"error,omitempty"`     // why the last try failed
	Places     string            `json:"places,omitempty"`    // the group whose root its content places, from the begin of a try on
	Offered    bool              `json:"offered,omitempty"`   // an engine that is not finished can have it already
	HandedOver time.Time         `json:"handedOver,omitzero"` // since when Git owns it
	Started    time.Time         `json:"started,omitzero"`    // of the last try
	Ended      time.Time         `json:"ended,omitzero"`      // of the last try
	Log        string            `json:"log,omitempty"`       // of the last call
}

// Source is the input of a unit: a commit of the input repository, and the digest of what the unit takes from it.
type Source struct {
	Commit string `json:"commit"`
	Digest string `json:"digest"`
}

// Object is one Kubernetes object of a step. UID is empty until the write was answered.
type Object struct {
	Step       string `json:"step"`
	Cluster    string `json:"cluster,omitempty"` // only of a workload: the ID of the member that has it
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Namespace  string `json:"namespace,omitempty"`
	Name       string `json:"name"`
	UID        string `json:"uid,omitempty"`
	Existing   bool   `json:"existing,omitempty"` // the cluster made it, or it holds data: it is never deleted
}

// Title names the object for the operator.
func (o Object) Title() string {
	title := o.Kind + "/" + o.Name
	if o.Namespace != "" {
		title += " in " + o.Namespace
	}
	if o.Cluster != "" {
		title += " on " + o.Cluster
	}
	return title
}

// Failure is the end of a failed try.
type Failure struct {
	Code    string   `json:"code"`
	Message string   `json:"message"`
	Detail  []string `json:"detail,omitempty"`
}

// Records gives every record by unit. A damaged one is an error, never a missing one (CONTEXT-8). Then the map holds the
// others, only to be shown.
func (c *Context) Records() (map[string]Record, error) {
	folder, err := git.LockFolder(c.path("records"), unix.LOCK_SH)
	if err != nil && !git.Busy(err) { // a writer that was stopped changes nothing now
		return nil, damaged(c.path("records"), err)
	}
	defer folder.Close()
	entries, err := os.ReadDir(c.path("records"))
	if err != nil {
		return nil, damaged(c.path("records"), err)
	}
	records := map[string]Record{}
	var findings fail.List
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), unfinished) {
			continue
		}
		path := c.path("records/" + entry.Name())
		var r Record
		data, err := readFile(path)
		if err == nil {
			err = decode(data, &r)
		}
		if err == nil {
			err = r.check()
		}
		if err == nil && entry.Name() != slug(r.Unit)+".json" {
			err = fmt.Errorf("it is the record of %s, and that has another file name", r.Unit)
		}
		if err != nil {
			findings = append(findings, damaged(path, err))
			continue
		}
		records[r.Unit] = r
	}
	return records, findings.Err()
}

func (r Record) check() error {
	switch {
	case !unitName.MatchString(r.Unit):
		return fmt.Errorf("%q cannot be the name of a unit", r.Unit)
	case r.State != Working && r.State != Failed && r.State != Done:
		return fmt.Errorf("the state %q is unknown", r.State)
	case r.State == Failed && r.Error == nil:
		return errors.New("a failed try needs its error")
	case r.State == Done && (r.Removing || r.Destroying):
		return errors.New("a thing whose removal has begun is not done")
	}
	for _, s := range []Source{r.Built, r.Known} {
		if !git.ValidID(s.Commit) || s.Digest == "" {
			return errors.New("`built` and `known` each need a commit and a digest")
		}
	}
	return nil
}

// Put stores a record. When it returns, the record is on the disk, and the work that it announces can start. The commit
// that it names must have a state already, so that a copy of it is kept.
func (w *Writer) Put(r Record) error {
	r.Format = format
	if r.Known == (Source{}) {
		r.Known = r.Built
	}
	if err := r.check(); err != nil {
		return fmt.Errorf("the record of %s: %w", r.Unit, err)
	}
	ring, err := w.Keyring()
	if err != nil {
		return err
	}
	if r.Error != nil {
		text, err := json.Marshal([]any{r.Error.Message, r.Error.Detail})
		if err != nil {
			return err
		}
		// A failure is always recorded, also when its text has a password that is an ordinary word.
		if name := ring.FoundIn(text); name != "" {
			r.Error = &Failure{Code: r.Error.Code, Message: "The message is only in the log, because it holds the value of `" + name + "`."}
		}
	}
	data, err := encode(r)
	if err != nil {
		return err
	}
	var back Record
	if err := decode(data, &back); err != nil {
		return fmt.Errorf("the record of %s cannot be read back: %w", r.Unit, err)
	}
	given, err := json.Marshal(back.given())
	if err != nil {
		return err
	}
	if name := ring.FoundIn(given); name != "" {
		return fmt.Errorf("the record of %s would hold the secret value %s", r.Unit, name)
	}
	for _, name := range r.Secrets {
		if _, ok := ring[name]; !ok && r.State == Done {
			return fmt.Errorf("%s cannot be done: the keyring lacks %s, which it gave", r.Unit, name)
		}
	}
	return writeFile(w.path("records/"+slug(r.Unit)+".json"), data)
}

// given lists what programs and products gave for the record, without any name: a password can be a word that is also in
// the name of a unit, of a Secret or of an output (CONTEXT-9).
func (r Record) given() (all []any) {
	var add func(v any)
	add = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			for _, one := range v {
				add(one)
			}
		case []any:
			for _, one := range v {
				add(one)
			}
		default:
			all = append(all, v)
		}
	}
	add(r.Outputs)
	add(r.Facts)
	return all
}

// Drop removes a record, and before it every value that the unit gave (SECRETS-115). It is no error when there is none.
func (w *Writer) Drop(unit string) error {
	path := w.path("records/" + slug(unit) + ".json")
	var r Record
	data, err := readFile(path)
	if err == nil {
		err = decode(data, &r)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return damaged(path, err)
	}
	ring, err := w.Keyring()
	if err != nil {
		return err
	}
	if ring.Drop(unit, r.Secrets) {
		if err := w.ChangeKeyring(func(ring keyring.Ring) error { ring.Drop(unit, r.Secrets); return nil }); err != nil {
			return err
		}
	}
	return changeFolder(w.path("records"), func() error {
		if err := os.Remove(path); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	})
}
