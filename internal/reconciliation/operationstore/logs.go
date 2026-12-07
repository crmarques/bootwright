package operationstore

import (
	"context"
	"encoding/json"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/crmarques/bootwright/internal/canonicaljson"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const (
	MaxLogBytes           = 8 << 20
	AttemptLogBytes       = 128 << 10
	MaxOperationLogs      = 64
	RetainedLogBytes      = 128 << 20
	truncationMarkerBytes = 64
	logTailBytes          = 32 << 10
	// MaxAdapterOutputBytes bounds one run's retained output. It stays below
	// the area's own per-file limit, so the bound is this store's decision to
	// truncate rather than a write the area refuses.
	MaxAdapterOutputBytes = 4 << 20
	maxLogDetail          = 512
)

// MaxContextLogBytes is where an attempt's retained output is cut short; the
// JSONL logs keep their own bounds, so capacity alone never faults a log.
const MaxContextLogBytes = 256 << 20

// LogRecord is the only shape a private operation log accepts. Every field is
// bounded normalized product vocabulary; raw adapter bytes, terminal control
// sequences and anything an adapter marked sensitive never reach it.
type LogRecord struct {
	Time   string `json:"time"`
	Event  string `json:"event"`
	Block  string `json:"block,omitempty"`
	Group  string `json:"group,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// Log is troubleshooting material, never ownership evidence or a continuation
// cursor. It reports its own faults so the caller can stop new work. A failed
// write is sticky: nothing is appended after it, so a record that did land is
// never followed by one written past a gap.
type Log struct {
	area    Area
	stamp   func() (string, error)
	path    string
	limit   int
	written int
	dropped int
	closed  bool
	failed  error
}

func (l *Log) Path() string { return l.path }

// Failed reports whether a write to this log has failed.
func (l *Log) Failed() bool { return l != nil && l.failed != nil }

func OperationLogPath(id string) string { return path.Join(id, "operation.jsonl") }

// LogDirectory names where one operation's logs are written on the host, so a
// result can point an operator at work still in flight. It is empty when the
// log area reports no host location.
func (s *Store) LogDirectory(id string) string {
	location := s.logs.Location()
	if location == "" || id == "" {
		return ""
	}
	return path.Join(location, id)
}

func AttemptLogPath(id, block string, attempt, resolution int) (string, error) {
	name, err := reconciliation.FormatNumber(attempt)
	if err != nil {
		return "", err
	}
	file := "attempt-" + name
	if resolution != 0 {
		suffix, err := reconciliation.FormatNumber(resolution)
		if err != nil {
			return "", err
		}
		file += "-resolution-" + suffix
	}
	return path.Join(id, "blocks", block, file+".jsonl"), nil
}

const (
	OutputAttempt = "attempt"
	OutputRun     = "run"
	OutputInstall = "install"
)

// OutputRef identifies one retained output within the area that owns it.
type OutputRef struct {
	Kind                string
	Operation, Block    string
	Attempt, Resolution int
	Run, Install        string
}

func (r OutputRef) Path() (string, error) {
	switch r.Kind {
	case OutputAttempt:
		if reconciliation.ValidOperationID(r.Operation) && reconciliation.ValidSegment(r.Block) && r.Run == "" && r.Install == "" {
			log, err := AttemptLogPath(r.Operation, r.Block, r.Attempt, r.Resolution)
			if err != nil {
				return "", err
			}
			return AdapterOutputPath(log)
		}
	case OutputRun, OutputInstall:
		if r.Operation != "" || r.Block != "" || r.Attempt != 0 || r.Resolution != 0 {
			break
		}
		if r.Kind == OutputRun && r.Install == "" && validOutputNumber(r.Run, "run-") {
			return r.Run + ".output", nil
		}
		if r.Kind == OutputInstall && r.Run == "" && ValidInstallOutput(r.Install) {
			return r.Install + ".output", nil
		}
	}
	return "", defectError("a retained output must name a valid attempt, run or install")
}

func ValidInstallOutput(value string) bool {
	if validOutputNumber(value, "install-") {
		return true
	}
	digits, found := strings.CutPrefix(value, "install-")
	return found && len(digits) == 32 && strings.Trim(digits, "0123456789abcdef") == ""
}

func validOutputNumber(value, prefix string) bool {
	digits, found := strings.CutPrefix(value, prefix)
	_, err := reconciliation.ParseNumber(digits)
	return found && err == nil
}

// AdapterOutput retains what one adapter process printed on its own standard
// output and error, raw and unparsed. It is troubleshooting material only:
// nothing reads it back, and neither a full buffer nor a failed write ever
// changes the outcome the operation records. Tasks touching bound material
// use no_log. The lifecycle runner filters lent material before this writer
// receives it.
type AdapterOutput struct {
	// ctx is held because io.Writer has none and the writes arrive on the
	// adapter process's own goroutine. Close takes the live one instead.
	ctx  context.Context
	area Area
	path string
	// store is set for an attempt's output, which takes only the room
	// outputRoom leaves it beneath MaxContextLogBytes.
	store   *Store
	mutex   sync.Mutex
	pending []byte
	written int
	// limit is what this output keeps in all: MaxAdapterOutputBytes, lowered
	// to what it holds once its area reached MaxContextLogBytes.
	limit     int
	truncated bool
	closed    bool
	delay     time.Duration
	timer     *time.Timer
}

const (
	adapterOutputBatch = 8 << 10
	adapterOutputDelay = time.Second
)

// OpenAdapterOutput prepares the retained output beside an already open attempt
// log, whose own directory it shares. It cannot fail, because retention is not
// a precondition of the effect it records, and it is cut short once the log
// area holds MaxContextLogBytes.
func (s *Store) OpenAdapterOutput(ctx context.Context, target string) *AdapterOutput {
	return &AdapterOutput{ctx: ctx, area: s.logs, path: target, limit: MaxAdapterOutputBytes, store: s, delay: adapterOutputDelay}
}

// OpenRunOutput prepares a bounded run's output in the file its run area made.
func OpenRunOutput(ctx context.Context, area Area, target string) *AdapterOutput {
	return &AdapterOutput{ctx: ctx, area: area, path: target, limit: MaxAdapterOutputBytes, delay: adapterOutputDelay}
}

func (o *AdapterOutput) Write(value []byte) (int, error) {
	size := len(value)
	if o == nil {
		return size, nil
	}
	o.mutex.Lock()
	defer o.mutex.Unlock()
	if o.closed {
		return size, nil
	}
	if room := o.limit - o.written - len(o.pending); room < size {
		o.truncated = true
		value = value[:max(room, 0)]
	}
	o.pending = append(o.pending, value...)
	switch {
	case len(o.pending) >= adapterOutputBatch:
		o.stop()
		o.publish()
	case len(o.pending) > 0 && o.timer == nil:
		o.timer = time.AfterFunc(o.delay, o.flushPending)
	}
	return size, nil
}

func (o *AdapterOutput) flushPending() {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	o.timer = nil
	if !o.closed {
		o.publish()
	}
}

func (o *AdapterOutput) publish() {
	if o.flush(o.ctx) != nil && len(o.pending) > 0 && o.timer == nil {
		o.timer = time.AfterFunc(o.delay, o.flushPending)
	}
}

func (o *AdapterOutput) stop() {
	if o.timer != nil {
		o.timer.Stop()
		o.timer = nil
	}
}

// Close publishes whatever the run left buffered, even under a canceled
// context, because an interrupted run closes its output with that context.
func (o *AdapterOutput) Close(ctx context.Context) error {
	if o == nil {
		return nil
	}
	o.mutex.Lock()
	defer o.mutex.Unlock()
	if o.closed {
		return nil
	}
	o.closed = true
	o.stop()
	return o.flush(ctx)
}

// Retained reports the bytes this run published and whether its bound cut the
// output short, so the attempt log can record exactly what is on disk.
func (o *AdapterOutput) Retained() (int, bool) {
	if o == nil {
		return 0, false
	}
	o.mutex.Lock()
	defer o.mutex.Unlock()
	return o.written, o.truncated
}

func (o *AdapterOutput) flush(ctx context.Context) error {
	if len(o.pending) == 0 {
		return nil
	}
	ctx = context.WithoutCancel(ctx)
	if o.store != nil {
		taken, err := o.store.outputRoom(ctx, len(o.pending))
		if err != nil {
			return err
		}
		if taken < len(o.pending) {
			o.pending, o.limit, o.truncated = o.pending[:taken], o.written+taken, true
		}
		if taken == 0 {
			return nil
		}
	}
	if err := o.area.Append(ctx, o.path, o.pending); err != nil {
		if o.store != nil {
			o.store.returnRoom(len(o.pending))
		}
		return err
	}
	o.written += len(o.pending)
	o.pending = o.pending[:0]
	return nil
}

// AdapterOutputPath names the retained output beside the attempt log it
// belongs to, so one attempt's evidence stays together.
func AdapterOutputPath(logPath string) (string, error) {
	trimmed, found := strings.CutSuffix(logPath, ".jsonl")
	if !found || trimmed == "" {
		return "", defectError("an adapter output path requires its attempt log")
	}
	return trimmed + ".output", nil
}

func (s *Store) logNow() (string, error) {
	if s.clock == nil {
		return "", defectError("private log timestamps require an injected clock")
	}
	value := s.clock().UTC().Truncate(time.Millisecond).Format(time.RFC3339Nano)
	if !validLogTime(value) {
		return "", defectError("the private log timestamp is invalid")
	}
	return value, nil
}

func validLogTime(value string) bool {
	if len(value) == 0 || len(value) > maxTimestamp {
		return false
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	return err == nil && parsed.UTC().Format(time.RFC3339Nano) == value
}

// OpenLog establishes the logging boundary before its effect or observation
// runs. A failure here is a durable operation fault, not a warning.
func (s *Store) OpenLog(ctx context.Context, target string) (*Log, error) {
	if err := s.logs.EnsureDirectory(ctx, path.Dir(target)); err != nil {
		return nil, err
	}
	log := &Log{area: s.logs, stamp: s.logNow, path: target, limit: MaxLogBytes}
	if attemptLog(target) {
		log.limit = AttemptLogBytes
	}
	entries, err := s.logs.Entries(ctx, path.Dir(target))
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.Name == path.Base(target) && !entry.Directory {
			log.written = int(entry.Size)
		}
	}
	if err := log.Append(ctx, LogRecord{Event: "opened"}); err != nil {
		return nil, err
	}
	return log, nil
}

func (l *Log) Append(ctx context.Context, record LogRecord) error {
	if l == nil || l.closed {
		return defectError("the private operation log is not open")
	}
	if l.failed != nil {
		return l.failed
	}
	stamp, err := l.stamp()
	if err != nil {
		l.failed = err
		return err
	}
	record.Time = stamp
	record.Event = safeLogText(record.Event, maxLogDetail)
	record.Block = safeLogText(record.Block, maxLogDetail)
	record.Group = safeLogText(record.Group, maxLogDetail)
	record.Detail = safeLogText(record.Detail, maxLogDetail)
	if record.Event == "" {
		return defectError("a private operation log record requires its event")
	}
	line, err := json.Marshal(record)
	if err != nil {
		return defectError("a private operation log record could not be encoded")
	}
	line = append(line, '\n')
	limit := l.limit
	switch record.Event {
	case "group", "tool-log", "tool-progress":
		limit -= logTailBytes
	}
	room := truncationMarkerBytes
	if l.dropped == 0 {
		room += truncationMarkerBytes
	}
	if l.written+len(line)+room > limit {
		l.dropped++
		if l.dropped == 1 {
			return l.markDropped(ctx, 1)
		}
		return nil
	}
	return l.appendLine(ctx, line)
}

func (l *Log) appendLine(ctx context.Context, line []byte) error {
	if err := l.area.Append(ctx, l.path, line); err != nil {
		l.failed = err
		return err
	}
	l.written += len(line)
	return nil
}

func (l *Log) markDropped(ctx context.Context, count int) error {
	line, err := json.Marshal(struct {
		Truncated bool `json:"truncated"`
		Dropped   int  `json:"dropped"`
	}{true, count})
	if err != nil {
		return defectError("the private operation log truncation marker could not be encoded")
	}
	line = append(line, '\n')
	if l.written+len(line) > l.limit {
		// A reopened log can already be full, with its earlier marker intact.
		return nil
	}
	return l.appendLine(ctx, line)
}

// Close records drops since the first marker. A failed log appends nothing
// after the failure, which was reported when it happened.
func (l *Log) Close(ctx context.Context) error {
	if l == nil || l.closed {
		return nil
	}
	l.closed = true
	if l.dropped <= 1 || l.failed != nil {
		return nil
	}
	return l.markDropped(ctx, l.dropped-1)
}

func attemptLog(target string) bool {
	parts := strings.Split(target, "/")
	return len(parts) == 4 && parts[1] == "blocks" && strings.HasPrefix(parts[3], "attempt-")
}

// LogPaths lists created logs once, operation log first, then blocks in frozen
// plan order and their attempts and resolutions in numeric order. Each is named
// relative to the log root, as a structured result lists it, so an area that
// cannot place itself there names none rather than a path that reads as one.
func (s *Store) LogPaths(ctx context.Context, id string, plan reconciliation.Plan) ([]string, error) {
	reference := s.logs.Reference()
	if reference == "" {
		return nil, nil
	}
	var paths []string
	operation, err := s.logs.Entries(ctx, id)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(operation, func(entry Entry) bool { return !entry.Directory && entry.Name == path.Base(OperationLogPath(id)) }) {
		paths = append(paths, path.Join(reference, OperationLogPath(id)))
	}
	for _, block := range plan.Blocks {
		directory := path.Join(id, "blocks", block.ID)
		entries, err := s.logs.Entries(ctx, directory)
		if err != nil {
			return nil, err
		}
		names := make([]string, 0, len(entries))
		outputs := map[string]bool{}
		for _, entry := range entries {
			if entry.Directory {
				continue
			}
			if strings.HasSuffix(entry.Name, ".jsonl") {
				names = append(names, entry.Name)
			}
			if strings.HasSuffix(entry.Name, ".output") {
				outputs[entry.Name] = true
			}
		}
		slices.Sort(names)
		for _, name := range names {
			paths = append(paths, path.Join(reference, directory, name))
			if retained, found := outputs[strings.TrimSuffix(name, ".jsonl")+".output"]; found && retained {
				paths = append(paths, path.Join(reference, directory, strings.TrimSuffix(name, ".jsonl")+".output"))
			}
		}
	}
	return paths, nil
}

func safeLogText(value string, limit int) string {
	if value == "" {
		return ""
	}
	if !utf8.ValidString(value) || len(value) > limit {
		value = strings.ToValidUTF8(value, "")
		if len(value) > limit {
			value = value[:limit]
			for !utf8.ValidString(value) && len(value) > 0 {
				value = value[:len(value)-1]
			}
		}
	}
	return strings.Map(func(c rune) rune {
		if c < 0x20 || c == 0x7f {
			return -1
		}
		return c
	}, value)
}

type LogLine struct {
	Record    LogRecord
	Truncated bool
	Dropped   int
}

func DecodeLogLine(line []byte) (LogLine, bool) {
	var marker struct {
		Truncated bool `json:"truncated"`
		Dropped   int  `json:"dropped"`
	}
	if canonicaljson.DecodeClosed(line, &marker) == nil && marker.Truncated && marker.Dropped > 0 {
		return LogLine{Truncated: true, Dropped: marker.Dropped}, true
	}
	var record LogRecord
	if canonicaljson.DecodeClosed(line, &record) != nil || record.Event == "" || !validLogTime(record.Time) {
		return LogLine{}, false
	}
	for _, field := range []string{record.Event, record.Block, record.Group, record.Detail} {
		if safeLogText(field, maxLogDetail) != field {
			return LogLine{}, false
		}
	}
	return LogLine{Record: record}, true
}

type AttemptFile struct {
	Attempt    int
	Resolution int
	Output     bool
}

func ParseAttemptFile(name string) (AttemptFile, bool) {
	rest, found := strings.CutPrefix(name, "attempt-")
	if !found {
		return AttemptFile{}, false
	}
	file := AttemptFile{}
	switch {
	case strings.HasSuffix(rest, ".output"):
		rest, file.Output = strings.TrimSuffix(rest, ".output"), true
	case strings.HasSuffix(rest, ".jsonl"):
		rest = strings.TrimSuffix(rest, ".jsonl")
	default:
		return AttemptFile{}, false
	}
	attempt, resolution, resolved := strings.Cut(rest, "-resolution-")
	number, err := reconciliation.ParseNumber(attempt)
	if err != nil {
		return AttemptFile{}, false
	}
	file.Attempt = number
	if resolved {
		if file.Resolution, err = reconciliation.ParseNumber(resolution); err != nil {
			return AttemptFile{}, false
		}
	}
	return file, true
}

type OutputFile struct {
	Path       string
	Attempt    int
	Resolution int
	Size       int64
	Modified   time.Time
}

type AttemptActivity struct {
	Output     OutputFile
	LastUpdate time.Time
}

func (s *Store) LatestOutput(ctx context.Context, id, block string, attempt int) (OutputFile, bool, error) {
	activity, err := s.AttemptActivity(ctx, id, block, attempt)
	return activity.Output, activity.Output.Path != "", err
}

// AttemptActivity uses one directory listing for the newest output and the
// most recent log or output write within the requested attempt.
func (s *Store) AttemptActivity(ctx context.Context, id, block string, attempt int) (AttemptActivity, error) {
	if !reconciliation.ValidOperationID(id) || !reconciliation.ValidSegment(block) {
		return AttemptActivity{}, defectError("a retained output is named by its operation and block")
	}
	directory := path.Join(id, "blocks", block)
	entries, err := s.logs.Entries(ctx, directory)
	if err != nil {
		return AttemptActivity{}, err
	}
	var activity AttemptActivity
	for _, entry := range entries {
		file, valid := ParseAttemptFile(entry.Name)
		if entry.Directory || !valid || attempt > 0 && file.Attempt != attempt {
			continue
		}
		if entry.Modified.After(activity.LastUpdate) {
			activity.LastUpdate = entry.Modified
		}
		latest := activity.Output
		if !file.Output || file.Attempt < latest.Attempt || file.Attempt == latest.Attempt && file.Resolution < latest.Resolution {
			continue
		}
		activity.Output = OutputFile{Path: path.Join(directory, entry.Name), Attempt: file.Attempt,
			Resolution: file.Resolution, Size: entry.Size, Modified: entry.Modified}
	}
	return activity, nil
}
