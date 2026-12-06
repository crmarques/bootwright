package logview

import (
	"bytes"
	"container/heap"
	"context"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type tracked struct {
	file       LogFile
	path       string
	block      string
	attempt    int
	resolution int
	order      int
	offset     int64
	pending    []byte
	cut        bool
	lastTime   time.Time
}

func (t *tracked) read() ([][]byte, error) {
	size, err := t.file.Size()
	if err != nil {
		return nil, err
	}
	var lines [][]byte
	for t.offset < size {
		data, err := t.file.ReadRange(t.offset, int(min(readChunkBytes, size-t.offset)))
		if err != nil {
			return lines, err
		}
		lines = append(lines, t.split(data)...)
		t.offset += int64(len(data))
		if len(data) == 0 {
			break
		}
	}
	return lines, nil
}

func (t *tracked) split(data []byte) [][]byte {
	var lines [][]byte
	for len(data) > 0 {
		index := bytes.IndexByte(data, '\n')
		part := data
		if index >= 0 {
			part = data[:index]
		}
		if !t.cut {
			if room := MaxLineBytes - len(t.pending); len(part) > room {
				t.pending = append(t.pending, part[:room]...)
				lines = append(lines, t.take())
				t.cut = true
			} else {
				t.pending = append(t.pending, part...)
			}
		}
		if index < 0 {
			break
		}
		if !t.cut {
			lines = append(lines, t.take())
		}
		t.cut = false
		data = data[index+1:]
	}
	return lines
}

func (t *tracked) take() []byte {
	line := bytes.Clone(bytes.TrimSuffix(t.pending, []byte{'\r'}))
	t.pending = t.pending[:0]
	return line
}

func (t *tracked) flush() [][]byte {
	if t.cut || len(t.pending) == 0 {
		t.pending, t.cut = t.pending[:0], false
		return nil
	}
	return [][]byte{t.take()}
}

type keyedEvent struct {
	event Event
	time  time.Time
	file  *tracked
}

type session struct {
	service   Service
	name      string
	selection Selection
	operation string
	verb      string
	blocks    []string
	planned   bool
	reference string
	log       *tracked
	files     map[string][]*tracked
	outputs   map[string]*tracked
	retiring  map[string][]*tracked
	seen      map[string]string
	records   map[string]operationstore.BlockRecord
	state     reconciliation.OperationState
	current   bool
	mutating  bool
	warnings  []diagnostics.Diagnostic
	tools     map[string]*toolTail
}

func newSession(service Service, name string, selection Selection) *session {
	return &session{service: service, name: name, selection: selection, files: map[string][]*tracked{},
		outputs: map[string]*tracked{}, retiring: map[string][]*tracked{}, seen: map[string]string{}, records: map[string]operationstore.BlockRecord{}}
}

func (s *session) close() {
	s.releaseToolSnapshots()
	if s.log != nil {
		s.log.file.Close()
	}
	for _, files := range s.files {
		for _, file := range files {
			file.file.Close()
		}
	}
	for _, output := range s.outputs {
		output.file.Close()
	}
	for _, outputs := range s.retiring {
		for _, output := range outputs {
			output.file.Close()
		}
	}
}

func (s *session) selected() []string {
	if s.selection.Block != "" {
		return []string{s.selection.Block}
	}
	return s.blocks
}

func (s *session) poll(ctx context.Context, first, follow bool) error {
	return s.service.workspace.ReadLogs(ctx, s.name, func(view View) error {
		store := s.service.store(view)
		if first {
			if err := s.resolve(ctx, view, store, follow); err != nil {
				return err
			}
		}
		if !first {
			if err := s.readOperation(ctx, view, store, follow); err != nil {
				return err
			}
		}
		if len(s.warnings) != 0 {
			return s.openWithoutRecords(ctx, view, first)
		}
		index, err := store.Index(ctx)
		if err != nil {
			return err
		}
		s.current = index.Current == s.operation
		if !first && !s.planned {
			if s.blocks, err = blockDirectories(ctx, view, s.operation); err != nil {
				return err
			}
		}
		if first {
			if err := s.requireBlock(); err != nil {
				return err
			}
		}
		capturedTools := false
		for _, block := range s.selected() {
			if s.records[block].State == reconciliation.BlockDone {
				continue
			}
			record, err := store.Block(ctx, s.operation, block)
			if err != nil {
				if err := s.recordsUnavailable(ctx, view, follow, err); err != nil {
					return err
				}
				return s.openWithoutRecords(ctx, view, first)
			}
			s.records[block] = record
			if err := s.open(ctx, view, block, first, follow); err != nil {
				return err
			}
			if tool := s.tools[block]; follow && tool != nil && s.current &&
				(!first || s.state == reconciliation.OperationRunning && record.State == reconciliation.BlockRunning) &&
				record.Attempts > 0 {
				tool.capture()
				capturedTools = true
			}
		}
		if capturedTools {
			latest, err := store.Index(ctx)
			if err != nil {
				return err
			}
			s.current = latest.Current == s.operation
			if !s.current {
				s.releaseToolSnapshots()
			}
		}
		s.mutating = false
		if follow && s.state == reconciliation.OperationRunning {
			s.mutating, err = view.Mutating(ctx)
		}
		return err
	})
}

func (s *session) resolve(ctx context.Context, view View, store OperationStore, follow bool) error {
	if s.operation = s.selection.Operation; s.operation == "" {
		index, err := store.Index(ctx)
		if err != nil {
			return err
		}
		if s.operation = index.Current; s.operation == "" {
			return notFound("context "+s.name+" has no operation", "run bootwright status --context "+s.name+" to see the context's state")
		}
	}
	entries, err := view.Records().Entries(ctx, s.operation)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return notFound("context "+s.name+" has no operation "+s.operation, "run bootwright status --context "+s.name+" to see the current operation")
	}
	s.reference = view.Logs().Reference()
	if err := s.readOperation(ctx, view, store, follow); err != nil {
		return err
	}
	if len(s.warnings) == 0 && slices.ContainsFunc(entries, func(entry operationstore.Entry) bool { return entry.Name == "plan.json" && !entry.Directory }) {
		plan, err := store.ReadPlan(ctx, s.operation)
		if err != nil {
			if err := s.recordsUnavailable(ctx, view, follow, err); err != nil {
				return err
			}
		} else {
			s.readPlan(plan, follow)
		}
	}
	if !s.planned && len(s.warnings) == 0 {
		if s.blocks, err = blockDirectories(ctx, view, s.operation); err != nil {
			return err
		}
	}
	log, found, err := view.Open(ctx, operationstore.OperationLogPath(s.operation))
	if err != nil {
		return err
	}
	if !found {
		return notFound("operation "+s.operation+" of context "+s.name+" has no retained log",
			"the log root keeps fewer than "+strconv.Itoa(operationstore.MaxOperationLogs)+" operations' logs, the newest first, within "+strconv.Itoa(operationstore.RetainedLogBytes>>20)+" MiB; run bootwright status --context "+s.name+" for its durable records")
	}
	s.log = &tracked{file: log, path: operationstore.OperationLogPath(s.operation)}
	return nil
}

func (s *session) readOperation(ctx context.Context, view View, store OperationStore, follow bool) error {
	operation, err := store.ReadOperation(ctx, s.operation)
	if err != nil {
		return s.recordsUnavailable(ctx, view, follow, err)
	}
	s.verb, s.state = string(operation.Verb), operation.State
	return nil
}

func (s *session) readPlan(plan reconciliation.Plan, follow bool) {
	// Treat a frozen ID as exact, including an ID consisting only of
	// digits. Otherwise a number selects a place in the verified plan.
	if _, found := plan.Block(s.selection.Block); !found {
		if position, err := strconv.Atoi(s.selection.Block); err == nil &&
			position > 0 && position <= len(plan.Blocks) && strconv.Itoa(position) == s.selection.Block {
			s.selection.Block = plan.Blocks[position-1].ID
		}
	}
	for _, block := range plan.Blocks {
		s.blocks = append(s.blocks, block.ID)
		if follow && s.verb == string(reconciliation.Apply) && s.service.options.ToolLog != nil &&
			(s.selection.Block == "" || s.selection.Block == block.ID) {
			if source, ok := s.service.options.ToolLog(s.name, block); ok {
				if s.tools == nil {
					s.tools = make(map[string]*toolTail)
				}
				s.tools[block.ID] = &toolTail{source: source}
			}
		}
	}
	s.planned = true
}

func (s *session) recordsUnavailable(ctx context.Context, view View, follow bool, cause error) error {
	if follow || !operationstore.RecordUnreadable(cause) {
		return cause
	}
	blocks, err := blockDirectories(ctx, view, s.operation)
	if err != nil {
		return err
	}
	reported := diagnostics.Of(cause)[0]
	warning := diagnostics.Of(logsRecordsUnreadable.Fail(
		"the records of operation "+s.operation+" could not be read ("+reported.Code+"): "+reported.Message,
		"run bootwright status --context "+s.name+" to see the refusal of the record"))[0]
	warning.Severity = "warning"
	s.warnings = []diagnostics.Diagnostic{warning}
	s.verb, s.state, s.planned, s.blocks = noValue, reconciliation.OperationState(noValue), false, blocks
	return nil
}

func (s *session) requireBlock() error {
	block := s.selection.Block
	if block == "" || slices.Contains(s.blocks, block) {
		return nil
	}
	description := " froze no step "
	if !s.planned && strings.Trim(block, "0123456789") == "" {
		description = " has no readable frozen plan to resolve step number "
	} else if len(s.warnings) != 0 {
		description = " has no retained log for step "
	}
	return notFound("operation "+s.operation+" of context "+s.name+description+block,
		"run bootwright status --context "+s.name+" to see the operation's steps")
}

func (s *session) openWithoutRecords(ctx context.Context, view View, first bool) error {
	if err := s.requireBlock(); err != nil {
		return err
	}
	for _, block := range s.selected() {
		for _, file := range s.files[block] {
			file.order = s.order(block)
		}
		if err := s.open(ctx, view, block, first, false); err != nil {
			return err
		}
	}
	return nil
}

func blockDirectories(ctx context.Context, view View, operation string) ([]string, error) {
	entries, err := view.Logs().Entries(ctx, path.Join(operation, "blocks"))
	if err != nil {
		return nil, err
	}
	var blocks []string
	for _, entry := range entries {
		if entry.Directory && reconciliation.ValidSegment(entry.Name) {
			blocks = append(blocks, entry.Name)
		}
	}
	slices.Sort(blocks)
	return blocks, nil
}

func (s *session) order(block string) int {
	return slices.Index(s.blocks, block) + 1
}

func (s *session) open(ctx context.Context, view View, block string, first, follow bool) error {
	directory := path.Join(s.operation, "blocks", block)
	entries, err := view.Logs().Entries(ctx, directory)
	if err != nil {
		return err
	}
	record := s.records[block]
	var latest operationstore.AttemptFile
	latestName := ""
	for _, entry := range entries {
		file, valid := operationstore.ParseAttemptFile(entry.Name)
		if entry.Directory || !valid {
			continue
		}
		if file.Output {
			if record.Attempts > 0 && file.Attempt == record.Attempts && (latestName == "" || file.Resolution > latest.Resolution) {
				latest, latestName = file, entry.Name
			}
			continue
		}
		target := path.Join(directory, entry.Name)
		if slices.ContainsFunc(s.files[block], func(known *tracked) bool { return known.path == target }) {
			continue
		}
		handle, found, err := view.Open(ctx, target)
		if err != nil {
			return err
		}
		if found {
			s.files[block] = append(s.files[block], &tracked{file: handle, path: target, block: block, attempt: file.Attempt, resolution: file.Resolution, order: s.order(block)})
		}
	}
	slices.SortFunc(s.files[block], func(x, y *tracked) int {
		if x.attempt != y.attempt {
			return x.attempt - y.attempt
		}
		return x.resolution - y.resolution
	})
	if !follow || latestName == "" {
		return nil
	}
	target := path.Join(directory, latestName)
	fresh := s.seen[block] != target
	s.seen[block] = target
	if record.State != reconciliation.BlockRunning && (first || !fresh) {
		return nil
	}
	if known := s.outputs[block]; known != nil {
		if known.path == target {
			return nil
		}
		s.retiring[block] = append(s.retiring[block], known)
		delete(s.outputs, block)
	}
	handle, found, err := view.Open(ctx, target)
	if err != nil || !found {
		return err
	}
	s.outputs[block] = &tracked{file: handle, path: target, block: block, attempt: latest.Attempt, resolution: latest.Resolution}
	return nil
}

func (s *session) event(file *tracked, line []byte) keyedEvent {
	event := Event{Block: file.block, Attempt: file.attempt, Resolution: file.resolution}
	decoded, valid := operationstore.DecodeLogLine(line)
	switch {
	case !valid:
		event.Event, event.Detail = "unreadable", "a line of "+path.Join(s.reference, file.path)+" is not a log record"
	case decoded.Truncated:
		event.Event, event.Detail = "truncated", strconv.Itoa(decoded.Dropped)+" records dropped"
		if decoded.Dropped == 1 {
			event.Detail = "1 record dropped"
		}
	default:
		record := decoded.Record
		event.Time, event.Event, event.Group, event.Detail = record.Time, record.Event, record.Group, record.Detail
		file.lastTime, _ = time.Parse(time.RFC3339Nano, record.Time)
		if event.Block == "" {
			event.Block = record.Block
		}
		if record.Event == "opened" {
			event.Detail = s.verb + " " + s.operation
			if file.block != "" {
				event.Event, event.Detail = "started", "attempt "+strconv.Itoa(file.attempt)
				if file.resolution != 0 {
					event.Detail += " resolution " + strconv.Itoa(file.resolution)
				}
			}
		}
	}
	return keyedEvent{event: event, time: file.lastTime, file: file}
}

func (s *session) shown(event Event, file *tracked) bool {
	return s.selection.Block == "" || file != s.log || event.Block == s.selection.Block
}

func (s *session) jsonl() []*tracked {
	files := []*tracked{s.log}
	for _, block := range s.selected() {
		files = append(files, s.files[block]...)
	}
	return files
}

// logStreams compares the next event of each file. Taking only the first
// event keeps time corrections from reordering lines within their own file.
type logStreams [][]keyedEvent

func (streams logStreams) Len() int      { return len(streams) }
func (streams logStreams) Swap(i, j int) { streams[i], streams[j] = streams[j], streams[i] }
func (streams logStreams) Less(i, j int) bool {
	x, y := streams[i][0], streams[j][0]
	if order := x.time.Compare(y.time); order != 0 {
		return order < 0
	}
	if x.file.order != y.file.order {
		return x.file.order < y.file.order
	}
	if x.file.attempt != y.file.attempt {
		return x.file.attempt < y.file.attempt
	}
	return x.file.resolution < y.file.resolution
}
func (streams *logStreams) Push(value any) {
	*streams = append(*streams, value.([]keyedEvent))
}
func (streams *logStreams) Pop() any {
	last := len(*streams) - 1
	removed := (*streams)[last]
	(*streams)[last] = nil
	*streams = (*streams)[:last]
	return removed
}

func (s *session) history() ([]Event, error) {
	var streams logStreams
	total := 0
	for _, file := range s.jsonl() {
		lines, err := file.read()
		if err != nil {
			return nil, err
		}
		keyed := make([]keyedEvent, 0, len(lines))
		for _, line := range lines {
			if entry := s.event(file, line); s.shown(entry.event, file) {
				keyed = append(keyed, entry)
			}
		}
		if len(keyed) != 0 {
			streams = append(streams, keyed)
			total += len(keyed)
		}
	}
	heap.Init(&streams)
	events := make([]Event, 0, total)
	for len(streams) != 0 {
		events = append(events, streams[0][0].event)
		if len(streams[0]) == 1 {
			heap.Pop(&streams)
		} else {
			streams[0] = streams[0][1:]
			heap.Fix(&streams, 0)
		}
	}
	return events, nil
}
