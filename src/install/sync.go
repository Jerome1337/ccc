package install

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Jerome1337/ccc/src/cursor"
	"github.com/Jerome1337/ccc/src/diff"
	"github.com/Jerome1337/ccc/src/lock"
	"github.com/Jerome1337/ccc/src/term"
)

const (
	diffContext = 3
	// diffIndent lines the diff and the question up under the file name.
	diffIndent = "          "
	fileMode   = 0o644
	dirMode    = 0o755
)

type Prompter interface {
	CanAsk() bool
	Confirm(question string) bool
}

type Options struct {
	Content fs.FS
	// Source is the config repo Content was read from, saved in the lock for the next run.
	Source   string
	Target   string
	Mode     Mode
	IsUpdate bool
	IsForced bool
	// Cursor forces Cursor files on for this run. The repo's ccc.yml can turn them on too.
	Cursor   bool
	Prompter Prompter
	Out      io.Writer
	Version  string
}

// Result counts files ccc wrote or deleted, and edited files it left alone.
type Result struct {
	Changed int
	Skipped int
}

type syncer struct {
	options Options
	lock    lock.Lock
	result  Result
}

type change struct {
	dest    string
	root    string
	shipped []byte
	disk    []byte
	state   State
}

// errOutside means a lock entry points somewhere ccc must not write.
var errOutside = errors.New("path leaves the folder ccc is allowed to write")

// Sync brings the target folder to the shipped version and saves the lock, even after a partial failure.
func Sync(options Options) (Result, error) {
	entries, err := Manifest(options.Content, options.Mode)
	if err != nil {
		return Result{}, err
	}
	path := lockPath(options.Target, options.Mode)
	current, exists, err := lock.Read(path)
	if err != nil {
		return Result{}, err
	}

	if exists && current.Source != options.Source {
		fmt.Fprintf(options.Out, "  %s  %s → %s\n\n", term.Cyan("switch"), sourceName(current.Source), sourceName(options.Source))
	}
	entries, err = withCursor(options, entries)
	if err != nil {
		return Result{}, err
	}
	syncer := &syncer{options: options, lock: current}
	err = syncer.run(entries)
	syncer.lock.Version = options.Version
	syncer.lock.Source = options.Source

	return syncer.result, errors.Join(err, lock.Write(path, syncer.lock))
}

// withCursor appends the Cursor files generated from the Claude ones, when this run asked for them.
func withCursor(options Options, entries []Entry) ([]Entry, error) {
	on, err := cursor.Enabled(options.Content, options.Mode == Global, options.Cursor)
	if err != nil || !on {
		return entries, err
	}
	shipped := make(map[string]bool, len(entries))
	for _, entry := range entries {
		shipped[entry.Dest] = true
	}
	files, err := cursor.Generate(options.Content, SourceDir(options.Mode), shipped)
	if err != nil {
		return nil, err
	}
	note := "on, nothing to add"
	if len(files) > 0 {
		note = "on"
	}
	fmt.Fprintf(options.Out, "  %s  %s\n", term.Cyan("cursor"), term.Dim(note))
	for _, file := range files {
		root := lock.RootCursor
		if file.Home {
			root = lock.RootHome
		}
		entries = append(entries, Entry{Dest: file.Dest, Body: file.Body, Generated: true, Root: root})
	}
	slices.SortFunc(entries, func(a, b Entry) int { return strings.Compare(a.Dest, b.Dest) })

	return entries, nil
}

func sourceName(source string) string {
	if source == "" {
		return "the built-in config"
	}

	return source
}

func (syncer *syncer) run(entries []Entry) error {
	unshipped, err := syncer.unshippedPaths(entries)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := syncer.syncShipped(entry); err != nil {
			return err
		}
	}
	for _, dest := range unshipped {
		if err := syncer.syncUnshipped(dest); err != nil {
			return err
		}
	}

	return nil
}

// unshippedPaths is what ccc tracked before but no longer ships.
// Paths that would leave the target folder are dropped, so a hand-edited lock can't delete files elsewhere.
func (syncer *syncer) unshippedPaths(entries []Entry) ([]string, error) {
	candidates := slices.Collect(maps.Keys(syncer.lock.Files))
	slices.Sort(candidates)

	var paths []string
	for _, dest := range slices.Compact(candidates) {
		if slices.ContainsFunc(entries, func(entry Entry) bool { return entry.Dest == dest }) {
			continue
		}
		if _, err := syncer.locate(dest, syncer.lock.Files[dest].Root); errors.Is(err, errOutside) {
			continue
		} else if err != nil {
			return nil, err
		}
		paths = append(paths, dest)
	}

	return paths, nil
}

func (syncer *syncer) syncShipped(entry Entry) error {
	shipped, err := syncer.shippedBytes(entry)
	if err != nil {
		return err
	}
	path, err := syncer.locate(entry.Dest, entry.Root)
	if err != nil {
		return err
	}
	disk, diskHash, err := readDisk(path)
	if err != nil {
		return err
	}

	locked, isLocked := syncer.lock.Files[entry.Dest]
	state := State{
		IsShipped: true,
		Shipped:   hash(shipped),
		Disk:      diskHash,
		Locked:    locked,
		IsLocked:  isLocked,
	}
	current := change{dest: entry.Dest, root: entry.Root, shipped: shipped, disk: disk, state: state}

	return syncer.applyShipped(current, Decide(state, syncer.context()))
}

func (syncer *syncer) shippedBytes(entry Entry) ([]byte, error) {
	if entry.Generated {
		return entry.Body, nil
	}

	return fs.ReadFile(syncer.options.Content, entry.Source)
}

func (syncer *syncer) applyShipped(current change, action Action) error {
	switch action {
	case Keep:
		syncer.track(current.dest, current.state.Shipped, current.root)
		syncer.print(term.Dim("ok    "), current.show(), "")
	case Create:
		return syncer.write(current, term.Green("copy  "))
	case Overwrite:
		return syncer.write(current, term.Green("update"))
	case Ask:
		return syncer.ask(current)
	case Declined:
		syncer.skip(current.show(), "edited, keeping yours")
	case Skip:
		syncer.skip(current.show(), syncer.skipReason())
	}

	return nil
}

func (syncer *syncer) syncUnshipped(dest string) error {
	root := syncer.lock.Files[dest].Root
	path, err := syncer.locate(dest, root)
	if err != nil {
		return err
	}
	_, diskHash, err := readDisk(path)
	if err != nil {
		return err
	}

	locked, isLocked := syncer.lock.Files[dest]
	state := State{Disk: diskHash, Locked: locked, IsLocked: isLocked}
	delete(syncer.lock.Files, dest)

	switch Decide(state, syncer.context()) {
	case Remove:
		if err := os.Remove(path); err != nil {
			return err
		}
		syncer.removeEmpty(path, root)
		syncer.print(term.Cyan("delete"), displayPath(dest, root), "no longer shipped")
		syncer.result.Changed++
	case Release:
		syncer.print(term.Yellow("keep  "), displayPath(dest, root), "edited, no longer managed by ccc")
		syncer.result.Skipped++
	}

	return nil
}

func (syncer *syncer) ask(current change) error {
	syncer.print(term.Yellow("diff  "), current.show(), "- yours, + new version")
	changes := strings.TrimSuffix(diff.Unified(string(current.disk), string(current.shipped), diffContext), "\n")
	for _, line := range strings.Split(changes, "\n") {
		fmt.Fprintln(syncer.options.Out, diffIndent+colorDiffLine(line))
	}

	if syncer.options.Prompter.Confirm(fmt.Sprintf("%soverwrite %s?", diffIndent, current.show())) {
		return syncer.write(current, term.Green("update"))
	}
	entry := syncer.lock.Files[current.dest]
	entry.Declined = current.state.Shipped
	entry.Root = current.root
	syncer.lock.Files[current.dest] = entry
	syncer.skip(current.dest, "keeping yours")

	return nil
}

func colorDiffLine(line string) string {
	switch {
	case strings.HasPrefix(line, "- "):
		return term.Red(line)
	case strings.HasPrefix(line, "+ "):
		return term.Green(line)
	case strings.HasPrefix(line, "@@"):
		return term.Cyan(line)
	}

	return line
}

func (syncer *syncer) write(current change, label string) error {
	path, err := syncer.locate(current.dest, current.root)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
		return err
	}
	if err := os.WriteFile(path, current.shipped, fileMode); err != nil {
		return err
	}
	syncer.track(current.dest, current.state.Shipped, current.root)
	syncer.print(label, current.show(), "")
	syncer.result.Changed++

	return nil
}

func (syncer *syncer) track(dest, sha, root string) {
	syncer.lock.Files[dest] = lock.File{SHA256: sha, Root: root}
}

func (current change) show() string {
	return displayPath(current.dest, current.root)
}

func displayPath(dest, root string) string {
	if root == lock.RootHome {
		return "~/" + dest
	}

	return dest
}

// locate returns the file to read or write. A hand-edited lock can't point it outside
// the target folder, or outside ~/.cursor for a home rule.
func (syncer *syncer) locate(dest, root string) (string, error) {
	switch root {
	case "", lock.RootCursor:
		if !filepath.IsLocal(filepath.FromSlash(dest)) {
			return "", errOutside
		}

		return toOSPath(syncer.options.Target, dest), nil
	case lock.RootHome:
		return homeCursorPath(dest)
	default:
		return "", errOutside
	}
}

func homeCursorPath(dest string) (string, error) {
	cleaned := path.Clean(dest)
	if cleaned != ".cursor" && !strings.HasPrefix(cleaned, ".cursor/") {
		return "", errOutside
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(home, filepath.FromSlash(cleaned)), nil
}

// removeEmpty drops folders a removal left empty. It stops at the Claude config root,
// the project root for a generated project rule, or ~/.cursor for a user rule.
func (syncer *syncer) removeEmpty(filePath, root string) {
	stop := configRoot(syncer.options.Target, syncer.options.Mode)
	switch root {
	case lock.RootHome:
		home, err := os.UserHomeDir()
		if err != nil {
			return
		}
		stop = filepath.Join(home, ".cursor")
	case lock.RootCursor:
		stop = syncer.options.Target
	}
	removeEmptyParents(filepath.Dir(filePath), stop)
}

func (syncer *syncer) skip(dest, reason string) {
	syncer.print(term.Yellow("skip  "), dest, reason)
	syncer.result.Skipped++
}

func (syncer *syncer) skipReason() string {
	if syncer.options.IsUpdate {
		return "edited, run ccc update in a terminal to review it"
	}

	return "edited, run ccc update to review it, or --force to overwrite"
}

func (syncer *syncer) context() Context {
	return Context{
		IsUpdate:  syncer.options.IsUpdate,
		CanPrompt: syncer.options.Prompter.CanAsk(),
		IsForced:  syncer.options.IsForced,
	}
}

func (syncer *syncer) print(label, dest, detail string) {
	if detail == "" {
		fmt.Fprintf(syncer.options.Out, "  %s  %s\n", label, dest)

		return
	}
	fmt.Fprintf(syncer.options.Out, "  %s  %s %s\n", label, dest, term.Dim("("+detail+")"))
}

// readDisk returns the file and its hash; the hash is empty when the file doesn't exist.
func readDisk(path string) ([]byte, string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}

	return data, hash(data), nil
}

func hash(data []byte) string {
	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:])
}

// removeEmptyParents deletes folders left empty by a removal, never the config root itself.
func removeEmptyParents(dir, root string) {
	for dir != root && strings.HasPrefix(dir, root+string(filepath.Separator)) {
		if os.Remove(dir) != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}
