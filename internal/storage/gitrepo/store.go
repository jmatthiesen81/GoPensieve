// Package gitrepo stores every idea as its own bare Git repository
// (docs/en/storage.md). It writes commits without a working tree, publishes them with a
// compare-and-swap update of refs/heads/main and reads trees, history and
// diffs directly from the object database.
//
// The package relies on the single-instance guarantee (internal/instancelock):
// per-repository mutexes serialize writers inside the one process that may use
// the data directory.
package gitrepo

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"golang.org/x/sys/unix"

	"gopensieve/internal/storage/repopath"
)

// MainRef is the only branch (linear history, docs/en/storage.md).
const MainRef = plumbing.ReferenceName("refs/heads/main")

var (
	ErrNotFound      = errors.New("not found")
	ErrExists        = errors.New("already exists")
	ErrInvalidChange = errors.New("invalid change")
	ErrNoChanges     = errors.New("changeset is empty")
)

// ConflictError reports that main moved away from the expected base commit.
type ConflictError struct {
	Head string
}

func (e *ConflictError) Error() string { return "revision conflict, current head is " + e.Head }

// Op is a changeset operation (docs/en/mcp.md).
type Op string

const (
	OpCreate Op = "create"
	OpUpdate Op = "update"
	OpAppend Op = "append"
	OpDelete Op = "delete"
)

// Change modifies one file.
type Change struct {
	Path    string
	Op      Op
	Content []byte
}

// Signature identifies author and committer. Set by the server, never by
// the client (docs/en/storage.md).
type Signature struct {
	Name  string
	Email string
	When  time.Time
}

// Trailer is a server-reserved commit trailer such as Operation-Id.
type Trailer struct {
	Key, Value string
}

// CommitRequest describes one atomic change.
type CommitRequest struct {
	// Base is the commit the client read. It must equal the current head.
	Base     string
	Message  string
	Author   Signature
	Trailers []Trailer
	Changes  []Change
	// Validate, if set, checks the complete resulting tree before anything is
	// published, e.g. idea.yaml and frontmatter schemas.
	Validate func(files map[string][]byte) error
	// BeforePublish runs while the repository lock is held, right before
	// the ref update. Used to re-check permissions and quotas (docs/en/storage.md).
	BeforePublish func() error
}

// FileStat is the change summary of one file.
type FileStat struct {
	Path       string
	Change     string // added | modified | deleted
	Insertions int
	Deletions  int
}

// Result of a commit.
type Result struct {
	Commit     string
	Parent     string
	Files      []FileStat
	Insertions int
	Deletions  int
	// Unchanged is true if the changes produced the identical tree; no
	// commit is created then (docs/en/storage.md: no empty commits).
	Unchanged bool
}

// Store manages the repositories below a root directory.
type Store struct {
	root  string // <data>/workspaces
	tmp   string // <data>/tmp, same file system as root
	locks sync.Map
	// LineStats computes insertions and deletions for a modified file.
	LineStats func(old, new []byte) (ins, del int)
	// Sync flushes the file system before a ref update so that a published
	// commit never points to objects that were lost in a crash.
	Sync bool
}

// New creates a store. root and tmp must be on the same file system.
func New(root, tmp string) (*Store, error) {
	for _, d := range []string{root, tmp} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			return nil, err
		}
	}
	return &Store{root: root, tmp: tmp, Sync: true, LineStats: simpleLineStats}, nil
}

// Root returns the directory that contains the workspace directories.
func (s *Store) Root() string { return s.root }

// Path returns the repository directory of an idea. IDs must be validated
// UUIDs; the store additionally rejects anything that is not a plain name.
func (s *Store) Path(workspace, idea string) (string, error) {
	if !plainName(workspace) || !plainName(idea) {
		return "", fmt.Errorf("%w: invalid id", ErrNotFound)
	}
	return filepath.Join(s.root, workspace, "repositories", idea+".git"), nil
}

func plainName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

func (s *Store) lock(dir string) func() {
	v, _ := s.locks.LoadOrStore(dir, &sync.Mutex{})
	m := v.(*sync.Mutex)
	m.Lock()
	return m.Unlock
}

func open(dir string) (*git.Repository, error) {
	r, err := git.PlainOpen(dir)
	if errors.Is(err, git.ErrRepositoryNotExists) {
		return nil, ErrNotFound
	}
	return r, err
}

// Create initializes a new repository with an initial commit. The repository
// is built in the temporary directory and moved into place atomically, so a
// crash never leaves a half-initialized repository behind (docs/en/storage.md).
func (s *Store) Create(workspace, idea string, req CommitRequest) (Result, error) {
	dir, err := s.Path(workspace, idea)
	if err != nil {
		return Result{}, err
	}
	unlock := s.lock(dir)
	defer unlock()
	if _, err := os.Stat(dir); err == nil {
		return Result{}, ErrExists
	}
	tmpDir, err := os.MkdirTemp(s.tmp, "create-"+idea+"-")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(tmpDir)
	r, err := git.PlainInitWithOptions(tmpDir, &git.PlainInitOptions{
		Bare: true, InitOptions: git.InitOptions{DefaultBranch: MainRef},
	})
	if err != nil {
		return Result{}, err
	}
	req.Base = ""
	res, err := s.commit(r, tmpDir, req, true)
	if err != nil {
		return Result{}, err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o750); err != nil {
		return Result{}, err
	}
	if err := s.sync(tmpDir); err != nil {
		return Result{}, err
	}
	if err := os.Rename(tmpDir, dir); err != nil {
		return Result{}, fmt.Errorf("publish repository: %w", err)
	}
	return res, s.sync(filepath.Dir(dir))
}

// Commit applies req atomically.
func (s *Store) Commit(workspace, idea string, req CommitRequest) (Result, error) {
	dir, err := s.Path(workspace, idea)
	if err != nil {
		return Result{}, err
	}
	unlock := s.lock(dir)
	defer unlock()
	r, err := open(dir)
	if err != nil {
		return Result{}, err
	}
	return s.commit(r, dir, req, false)
}

func (s *Store) commit(r *git.Repository, dir string, req CommitRequest, initial bool) (Result, error) {
	if len(req.Changes) == 0 {
		return Result{}, ErrNoChanges
	}
	if strings.TrimSpace(req.Message) == "" {
		return Result{}, fmt.Errorf("%w: commit message is empty", ErrInvalidChange)
	}
	head, err := headHash(r)
	if err != nil {
		return Result{}, err
	}
	if !initial && head.String() != req.Base {
		return Result{}, &ConflictError{Head: head.String()}
	}

	// Current state as path → blob hash.
	files := map[string]plumbing.Hash{}
	if !head.IsZero() {
		c, err := r.CommitObject(head)
		if err != nil {
			return Result{}, err
		}
		if files, err = flatten(r, c.TreeHash); err != nil {
			return Result{}, err
		}
	}
	oldFiles := make(map[string]plumbing.Hash, len(files))
	for k, v := range files {
		oldFiles[k] = v
	}

	contents := map[string][]byte{}
	seen := map[string]bool{}
	for _, ch := range req.Changes {
		p, err := repopath.Clean(ch.Path)
		if err != nil {
			return Result{}, err
		}
		if seen[p] {
			return Result{}, fmt.Errorf("%w: %s appears twice", ErrInvalidChange, p)
		}
		seen[p] = true
		_, exists := files[p]
		switch ch.Op {
		case OpCreate:
			if exists {
				return Result{}, fmt.Errorf("%w: create %s: file exists", ErrInvalidChange, p)
			}
			contents[p] = ch.Content
		case OpUpdate:
			if !exists {
				return Result{}, fmt.Errorf("%w: update %s: file does not exist", ErrInvalidChange, p)
			}
			contents[p] = ch.Content
		case OpAppend:
			if !exists {
				return Result{}, fmt.Errorf("%w: append %s: file does not exist", ErrInvalidChange, p)
			}
			old, err := readBlob(r, files[p])
			if err != nil {
				return Result{}, err
			}
			contents[p] = append(old, ch.Content...)
		case OpDelete:
			if !exists {
				return Result{}, fmt.Errorf("%w: delete %s: file does not exist", ErrInvalidChange, p)
			}
			delete(files, p)
		default:
			return Result{}, fmt.Errorf("%w: unknown operation %q", ErrInvalidChange, ch.Op)
		}
	}
	for p := range contents {
		files[p] = plumbing.ZeroHash // placeholder, replaced after writing blobs
	}
	if err := checkCaseCollisions(files); err != nil {
		return Result{}, err
	}
	if req.Validate != nil {
		all := make(map[string][]byte, len(files))
		for p, h := range files {
			if c, ok := contents[p]; ok {
				all[p] = c
				continue
			}
			b, err := readBlob(r, h)
			if err != nil {
				return Result{}, err
			}
			all[p] = b
		}
		if err := req.Validate(all); err != nil {
			return Result{}, err
		}
	}

	st := r.Storer
	for p, c := range contents {
		h, err := writeBlob(st, c)
		if err != nil {
			return Result{}, err
		}
		files[p] = h
	}
	tree, err := writeTree(st, files)
	if err != nil {
		return Result{}, err
	}
	res := Result{Parent: head.String()}
	if head.IsZero() {
		res.Parent = ""
	} else if c, err := r.CommitObject(head); err == nil && c.TreeHash == tree {
		res.Unchanged = true
		res.Commit = head.String()
		return res, nil
	}

	msg := strings.TrimRight(req.Message, "\n") + "\n"
	if len(req.Trailers) > 0 {
		msg += "\n"
		for _, t := range req.Trailers {
			msg += t.Key + ": " + strings.ReplaceAll(t.Value, "\n", " ") + "\n"
		}
	}
	sig := object.Signature{Name: req.Author.Name, Email: req.Author.Email, When: req.Author.When}
	commit := &object.Commit{Author: sig, Committer: sig, Message: msg, TreeHash: tree}
	if !head.IsZero() {
		commit.ParentHashes = []plumbing.Hash{head}
	}
	obj := st.NewEncodedObject()
	if err := commit.Encode(obj); err != nil {
		return Result{}, err
	}
	newHash, err := st.SetEncodedObject(obj)
	if err != nil {
		return Result{}, err
	}

	res.Files, res.Insertions, res.Deletions = s.stats(r, oldFiles, files)
	if req.BeforePublish != nil {
		if err := req.BeforePublish(); err != nil {
			return Result{}, err
		}
	}
	if err := s.sync(dir); err != nil {
		return Result{}, err
	}
	if err := updateRef(dir, MainRef, head, newHash); err != nil {
		return Result{}, err
	}
	res.Commit = newHash.String()
	return res, nil
}

func (s *Store) sync(dir string) error {
	if !s.Sync {
		return nil
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return unix.Syncfs(int(f.Fd()))
}

func checkCaseCollisions(files map[string]plumbing.Hash) error {
	keys := map[string]string{}
	dirs := map[string]bool{}
	for p := range files {
		k := repopath.FoldKey(p)
		if other, ok := keys[k]; ok {
			return fmt.Errorf("%w: %s and %s differ only in case", ErrInvalidChange, p, other)
		}
		keys[k] = p
		for d := filepath.Dir(p); d != "."; d = filepath.Dir(d) {
			dirs[repopath.FoldKey(d)] = true
		}
	}
	for k, p := range keys {
		if dirs[k] {
			return fmt.Errorf("%w: %s is both a file and a directory", ErrInvalidChange, p)
		}
	}
	return nil
}

func headHash(r *git.Repository) (plumbing.Hash, error) {
	ref, err := r.Reference(MainRef, true)
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		return plumbing.ZeroHash, nil
	}
	if err != nil {
		return plumbing.ZeroHash, err
	}
	return ref.Hash(), nil
}

// updateRef performs a compare-and-swap of ref using Git's lock file
// protocol: write <ref>.lock exclusively, verify the old value, fsync and
// rename. A crash leaves either the old or the new value, never a partial one.
func updateRef(dir string, ref plumbing.ReferenceName, old, new plumbing.Hash) error {
	path := filepath.Join(dir, filepath.FromSlash(ref.String()))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	lock := path + ".lock"
	f, err := os.OpenFile(lock, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			// Only a crash can leave a stale lock: this process holds the
			// repository mutex and is the only writer (instance lock).
			_ = os.Remove(lock)
			f, err = os.OpenFile(lock, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
		}
		if err != nil {
			return fmt.Errorf("lock %s: %w", ref, err)
		}
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(lock)
		}
	}()
	cur, err := readRefFile(dir, ref)
	if err != nil {
		f.Close()
		return err
	}
	if cur != old {
		f.Close()
		return &ConflictError{Head: cur.String()}
	}
	if _, err := f.WriteString(new.String() + "\n"); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(lock, path); err != nil {
		return err
	}
	committed = true
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// readRefFile reads a loose ref, falling back to packed-refs.
func readRefFile(dir string, ref plumbing.ReferenceName) (plumbing.Hash, error) {
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(ref.String())))
	if err == nil {
		return plumbing.NewHash(strings.TrimSpace(string(b))), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return plumbing.ZeroHash, err
	}
	packed, err := os.ReadFile(filepath.Join(dir, "packed-refs"))
	if errors.Is(err, os.ErrNotExist) {
		return plumbing.ZeroHash, nil
	}
	if err != nil {
		return plumbing.ZeroHash, err
	}
	for _, line := range strings.Split(string(packed), "\n") {
		if h, name, ok := strings.Cut(line, " "); ok && name == ref.String() {
			return plumbing.NewHash(h), nil
		}
	}
	return plumbing.ZeroHash, nil
}

func writeBlob(st storer.EncodedObjectStorer, content []byte) (plumbing.Hash, error) {
	obj := st.NewEncodedObject()
	obj.SetType(plumbing.BlobObject)
	obj.SetSize(int64(len(content)))
	w, err := obj.Writer()
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if _, err := w.Write(content); err != nil {
		return plumbing.ZeroHash, err
	}
	if err := w.Close(); err != nil {
		return plumbing.ZeroHash, err
	}
	return st.SetEncodedObject(obj)
}

// MaxReadBytes bounds every blob read into memory. GoPensieve never writes
// larger files (MAX_FILE_BYTES); the check protects against objects that
// came in from outside (docs/en/operations.md).
var MaxReadBytes int64 = 16 << 20

// ErrTooLarge reports a stored object above MaxReadBytes.
var ErrTooLarge = errors.New("object too large")

func readBlob(r *git.Repository, h plumbing.Hash) ([]byte, error) {
	if n, err := r.Storer.EncodedObjectSize(h); err == nil && n > MaxReadBytes {
		return nil, fmt.Errorf("%w: %d bytes", ErrTooLarge, n)
	}
	b, err := r.BlobObject(h)
	if err != nil {
		return nil, err
	}
	rd, err := b.Reader()
	if err != nil {
		return nil, err
	}
	defer rd.Close()
	return io.ReadAll(io.LimitReader(rd, MaxReadBytes))
}

// writeTree builds the nested tree objects for a flat path → blob map.
func writeTree(st storer.EncodedObjectStorer, files map[string]plumbing.Hash) (plumbing.Hash, error) {
	type dir struct {
		files map[string]plumbing.Hash
		dirs  map[string]*dir
	}
	newDir := func() *dir { return &dir{files: map[string]plumbing.Hash{}, dirs: map[string]*dir{}} }
	root := newDir()
	for p, h := range files {
		segs := strings.Split(p, "/")
		d := root
		for _, s := range segs[:len(segs)-1] {
			if d.dirs[s] == nil {
				d.dirs[s] = newDir()
			}
			d = d.dirs[s]
		}
		d.files[segs[len(segs)-1]] = h
	}
	var write func(d *dir) (plumbing.Hash, error)
	write = func(d *dir) (plumbing.Hash, error) {
		var entries []object.TreeEntry
		for name, h := range d.files {
			entries = append(entries, object.TreeEntry{Name: name, Mode: filemode.Regular, Hash: h})
		}
		for name, sub := range d.dirs {
			h, err := write(sub)
			if err != nil {
				return plumbing.ZeroHash, err
			}
			entries = append(entries, object.TreeEntry{Name: name, Mode: filemode.Dir, Hash: h})
		}
		// Git orders entries by name, comparing directories as "name/".
		key := func(e object.TreeEntry) string {
			if e.Mode == filemode.Dir {
				return e.Name + "/"
			}
			return e.Name
		}
		sort.Slice(entries, func(i, j int) bool { return key(entries[i]) < key(entries[j]) })
		obj := st.NewEncodedObject()
		if err := (&object.Tree{Entries: entries}).Encode(obj); err != nil {
			return plumbing.ZeroHash, err
		}
		return st.SetEncodedObject(obj)
	}
	return write(root)
}

// ErrUnsafeTree reports a tree that contains anything but regular files in
// valid paths: symlinks, submodules, executables or invalid names.
var ErrUnsafeTree = errors.New("unsafe tree entry")

// flatten returns all files of a tree as path → blob hash and rejects
// entries that GoPensieve never writes (docs/en/storage.md).
func flatten(r *git.Repository, treeHash plumbing.Hash) (map[string]plumbing.Hash, error) {
	t, err := r.TreeObject(treeHash)
	if err != nil {
		return nil, err
	}
	out := map[string]plumbing.Hash{}
	var walk func(t *object.Tree, prefix string) error
	walk = func(t *object.Tree, prefix string) error {
		for _, e := range t.Entries {
			p := prefix + e.Name
			switch e.Mode {
			case filemode.Dir:
				sub, err := r.TreeObject(e.Hash)
				if err != nil {
					return err
				}
				if err := walk(sub, p+"/"); err != nil {
					return err
				}
			case filemode.Regular, filemode.Deprecated:
				if _, err := repopath.Clean(p); err != nil {
					return fmt.Errorf("%w: %v", ErrUnsafeTree, err)
				}
				out[p] = e.Hash
			default:
				return fmt.Errorf("%w: %s has mode %s", ErrUnsafeTree, p, e.Mode)
			}
		}
		return nil
	}
	return out, walk(t, "")
}

func (s *Store) stats(r *git.Repository, old, new map[string]plumbing.Hash) ([]FileStat, int, int) {
	var out []FileStat
	tIns, tDel := 0, 0
	paths := map[string]bool{}
	for p := range old {
		paths[p] = true
	}
	for p := range new {
		paths[p] = true
	}
	for p := range paths {
		oh, inOld := old[p]
		nh, inNew := new[p]
		if inOld && inNew && oh == nh {
			continue
		}
		var ob, nb []byte
		if inOld {
			ob, _ = readBlob(r, oh)
		}
		if inNew {
			nb, _ = readBlob(r, nh)
		}
		fs := FileStat{Path: p, Change: "modified"}
		if !inOld {
			fs.Change = "added"
		} else if !inNew {
			fs.Change = "deleted"
		}
		fs.Insertions, fs.Deletions = s.LineStats(ob, nb)
		tIns += fs.Insertions
		tDel += fs.Deletions
		out = append(out, fs)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, tIns, tDel
}

// simpleLineStats counts added and removed lines as a multiset difference.
// The web layer computes exact hunks with internal/textdiff when needed.
func simpleLineStats(old, new []byte) (int, int) {
	count := map[string]int{}
	for _, l := range splitLines(old) {
		count[l]++
	}
	ins := 0
	for _, l := range splitLines(new) {
		if count[l] > 0 {
			count[l]--
		} else {
			ins++
		}
	}
	del := 0
	for _, n := range count {
		del += n
	}
	return ins, del
}

func splitLines(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

// Head returns the current commit of main, "" for an empty repository.
func (s *Store) Head(workspace, idea string) (string, error) {
	r, err := s.repo(workspace, idea)
	if err != nil {
		return "", err
	}
	h, err := headHash(r)
	if err != nil || h.IsZero() {
		return "", err
	}
	return h.String(), nil
}

func (s *Store) repo(workspace, idea string) (*git.Repository, error) {
	dir, err := s.Path(workspace, idea)
	if err != nil {
		return nil, err
	}
	return open(dir)
}

func (s *Store) resolve(r *git.Repository, commit string) (*object.Commit, error) {
	var h plumbing.Hash
	if commit == "" {
		var err error
		if h, err = headHash(r); err != nil {
			return nil, err
		}
		if h.IsZero() {
			return nil, ErrNotFound
		}
	} else {
		if len(commit) != 40 || !isHex(commit) {
			return nil, ErrNotFound
		}
		h = plumbing.NewHash(commit)
	}
	c, err := r.CommitObject(h)
	if errors.Is(err, plumbing.ErrObjectNotFound) {
		return nil, ErrNotFound
	}
	return c, err
}

func isHex(s string) bool {
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

// Entry is a file in a tree.
type Entry struct {
	Path string
	Size int64
}

// Tree lists all files at commit ("" = head).
func (s *Store) Tree(workspace, idea, commit string) ([]Entry, string, error) {
	r, err := s.repo(workspace, idea)
	if err != nil {
		return nil, "", err
	}
	c, err := s.resolve(r, commit)
	if err != nil {
		return nil, "", err
	}
	files, err := flatten(r, c.TreeHash)
	if err != nil {
		return nil, "", err
	}
	out := make([]Entry, 0, len(files))
	for p, h := range files {
		size, err := r.Storer.EncodedObjectSize(h)
		if err != nil {
			return nil, "", err
		}
		out = append(out, Entry{Path: p, Size: size})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, c.Hash.String(), nil
}

// ReadFile returns the content of path at commit ("" = head).
func (s *Store) ReadFile(workspace, idea, commit, path string) ([]byte, string, error) {
	p, err := repopath.Clean(path)
	if err != nil {
		return nil, "", ErrNotFound
	}
	r, err := s.repo(workspace, idea)
	if err != nil {
		return nil, "", err
	}
	c, err := s.resolve(r, commit)
	if err != nil {
		return nil, "", err
	}
	files, err := flatten(r, c.TreeHash)
	if err != nil {
		return nil, "", err
	}
	h, ok := files[p]
	if !ok {
		return nil, "", ErrNotFound
	}
	b, err := readBlob(r, h)
	return b, c.Hash.String(), err
}

// CommitInfo is one history entry.
type CommitInfo struct {
	Hash     string
	Parent   string
	Author   Signature
	Message  string // without trailers
	Trailers map[string]string
}

// Log returns up to limit commits from head, newest first. With a path, only
// commits that changed that path are returned.
func (s *Store) Log(workspace, idea, path string, limit int) ([]CommitInfo, error) {
	r, err := s.repo(workspace, idea)
	if err != nil {
		return nil, err
	}
	if path != "" {
		if path, err = repopath.Clean(path); err != nil {
			return nil, ErrNotFound
		}
	}
	c, err := s.resolve(r, "")
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []CommitInfo
	for c != nil && (limit <= 0 || len(out) < limit) {
		var parent *object.Commit
		if len(c.ParentHashes) > 0 {
			if parent, err = r.CommitObject(c.ParentHashes[0]); err != nil {
				return nil, err
			}
		}
		include := path == ""
		if !include {
			cur, _ := fileHash(r, c, path)
			var prev plumbing.Hash
			if parent != nil {
				prev, _ = fileHash(r, parent, path)
			}
			include = cur != prev
		}
		if include {
			out = append(out, info(c))
		}
		c = parent
	}
	return out, nil
}

func fileHash(r *git.Repository, c *object.Commit, p string) (plumbing.Hash, error) {
	t, err := c.Tree()
	if err != nil {
		return plumbing.ZeroHash, err
	}
	e, err := t.FindEntry(p)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	return e.Hash, nil
}

func info(c *object.Commit) CommitInfo {
	ci := CommitInfo{
		Hash:     c.Hash.String(),
		Author:   Signature{Name: c.Author.Name, Email: c.Author.Email, When: c.Author.When},
		Trailers: map[string]string{},
	}
	if len(c.ParentHashes) > 0 {
		ci.Parent = c.ParentHashes[0].String()
	}
	msg := strings.TrimRight(c.Message, "\n")
	if i := strings.LastIndex(msg, "\n\n"); i >= 0 {
		block := msg[i+2:]
		trailers := map[string]string{}
		ok := true
		for _, line := range strings.Split(block, "\n") {
			k, v, found := strings.Cut(line, ": ")
			if !found || strings.ContainsAny(k, " \t") || k == "" {
				ok = false
				break
			}
			trailers[k] = v
		}
		if ok {
			ci.Trailers = trailers
			msg = msg[:i]
		}
	}
	ci.Message = msg
	return ci
}

// FileDiff is the change of one file between two commits.
type FileDiff struct {
	Path   string
	Change string // added | modified | deleted
	Old    []byte
	New    []byte
}

// Diff compares two commits. An empty from compares against the parent of to.
func (s *Store) Diff(workspace, idea, from, to string) ([]FileDiff, error) {
	r, err := s.repo(workspace, idea)
	if err != nil {
		return nil, err
	}
	toC, err := s.resolve(r, to)
	if err != nil {
		return nil, err
	}
	newFiles, err := flatten(r, toC.TreeHash)
	if err != nil {
		return nil, err
	}
	oldFiles := map[string]plumbing.Hash{}
	if from == "" && len(toC.ParentHashes) > 0 {
		from = toC.ParentHashes[0].String()
	}
	if from != "" {
		fromC, err := s.resolve(r, from)
		if err != nil {
			return nil, err
		}
		if oldFiles, err = flatten(r, fromC.TreeHash); err != nil {
			return nil, err
		}
	}
	paths := map[string]bool{}
	for p := range oldFiles {
		paths[p] = true
	}
	for p := range newFiles {
		paths[p] = true
	}
	var out []FileDiff
	for p := range paths {
		oh, inOld := oldFiles[p]
		nh, inNew := newFiles[p]
		if inOld && inNew && oh == nh {
			continue
		}
		d := FileDiff{Path: p, Change: "modified"}
		if inOld {
			if d.Old, err = readBlob(r, oh); err != nil {
				return nil, err
			}
		} else {
			d.Change = "added"
		}
		if inNew {
			if d.New, err = readBlob(r, nh); err != nil {
				return nil, err
			}
		} else {
			d.Change = "deleted"
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}
