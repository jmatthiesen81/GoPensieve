package gitrepo

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/packfile"
)

// ErrInvalidBundle reports an unreadable or unsupported bundle.
var ErrInvalidBundle = errors.New("invalid bundle")

// WriteBundle writes main with its complete history as a Git bundle (v2),
// readable by `git clone` and `git bundle verify` (docs/en/operations.md, AC-15).
func (s *Store) WriteBundle(workspace, idea string, w io.Writer) error {
	r, err := s.repo(workspace, idea)
	if err != nil {
		return err
	}
	head, err := headHash(r)
	if err != nil {
		return err
	}
	if head.IsZero() {
		return ErrNotFound
	}
	hashes, err := reachable(r, head)
	if err != nil {
		return err
	}
	bw := bufio.NewWriter(w)
	fmt.Fprintf(bw, "# v2 git bundle\n%s %s\n\n", head, MainRef)
	if _, err := packfile.NewEncoder(bw, r.Storer, false).Encode(hashes, 10); err != nil {
		return err
	}
	return bw.Flush()
}

// reachable lists all objects reachable from tip.
func reachable(r *git.Repository, tip plumbing.Hash) ([]plumbing.Hash, error) {
	seen := map[plumbing.Hash]bool{}
	var out []plumbing.Hash
	add := func(h plumbing.Hash) bool {
		if seen[h] {
			return false
		}
		seen[h] = true
		out = append(out, h)
		return true
	}
	var walkTree func(h plumbing.Hash) error
	walkTree = func(h plumbing.Hash) error {
		if !add(h) {
			return nil
		}
		t, err := r.TreeObject(h)
		if err != nil {
			return err
		}
		for _, e := range t.Entries {
			if e.Mode == filemode.Dir {
				if err := walkTree(e.Hash); err != nil {
					return err
				}
			} else {
				add(e.Hash)
			}
		}
		return nil
	}
	queue := []plumbing.Hash{tip}
	for len(queue) > 0 {
		h := queue[0]
		queue = queue[1:]
		if !add(h) {
			continue
		}
		c, err := r.CommitObject(h)
		if err != nil {
			return nil, err
		}
		if err := walkTree(c.TreeHash); err != nil {
			return nil, err
		}
		queue = append(queue, c.ParentHashes...)
	}
	return out, nil
}

// ImportOptions limit and shape a bundle import (docs/en/operations.md).
type ImportOptions struct {
	MaxBytes     int64 // size of the bundle
	MaxFileBytes int64 // size of every file in every revision; 0 = unlimited
	MaxFiles     int   // files per revision; 0 = unlimited
	// Snapshot imports only the newest revision as a single commit if the
	// history is invalid (the newest revision itself must be valid).
	Snapshot bool
	// SnapshotCommit provides message, author and trailers of that commit.
	SnapshotCommit CommitRequest
	// Prepare receives the files of the imported newest revision and
	// returns the follow-up commit (new idea.yaml), or nil for none. It runs
	// before anything is published.
	Prepare func(files map[string][]byte) (*CommitRequest, error)
}

// ImportBundle creates a new repository from a Git bundle (docs/en/operations.md).
// The complete history is validated: it must be linear and every revision
// may only contain regular files in valid paths within the size limits.
// The repository is built in the temporary directory and published
// atomically; on any error nothing is left behind (AC-32). The second
// result reports a snapshot import.
func (s *Store) ImportBundle(workspace, idea string, bundle io.Reader, opt ImportOptions) (Result, bool, error) {
	dir, err := s.Path(workspace, idea)
	if err != nil {
		return Result{}, false, err
	}
	unlock := s.lock(dir)
	defer unlock()
	if _, err := os.Stat(dir); err == nil {
		return Result{}, false, ErrExists
	}
	limited := &limitReader{r: bundle, n: opt.MaxBytes}
	br := bufio.NewReader(limited)
	tip, err := readBundleHeader(br)
	if err != nil {
		return Result{}, false, err
	}
	if err := checkPackHeader(br); err != nil {
		return Result{}, false, err
	}

	tmpDir, err := os.MkdirTemp(s.tmp, "import-"+idea+"-")
	if err != nil {
		return Result{}, false, err
	}
	defer os.RemoveAll(tmpDir)
	r, err := git.PlainInitWithOptions(tmpDir, &git.PlainInitOptions{
		Bare: true, InitOptions: git.InitOptions{DefaultBranch: MainRef},
	})
	if err != nil {
		return Result{}, false, err
	}
	if err := packfile.UpdateObjectStorage(r.Storer, br); err != nil {
		if limited.exceeded {
			return Result{}, false, fmt.Errorf("%w: larger than %d bytes", ErrInvalidBundle, opt.MaxBytes)
		}
		return Result{}, false, fmt.Errorf("%w: %v", ErrInvalidBundle, err)
	}
	snapshot := false
	res := Result{Commit: tip.String()}
	var files map[string][]byte
	if herr := validateHistory(r, tip, opt); herr != nil {
		if !opt.Snapshot {
			return Result{}, false, herr
		}
		// Only the newest revision, as one new commit in a fresh repository.
		c, err := r.CommitObject(tip)
		if err != nil {
			return Result{}, false, fmt.Errorf("%w: missing commit %s", ErrInvalidBundle, tip)
		}
		if files, err = revisionFiles(r, c.TreeHash, opt); err != nil {
			return Result{}, false, fmt.Errorf("%w: the newest revision is not valid either: %v", ErrInvalidBundle, err)
		}
		os.RemoveAll(tmpDir)
		if err := os.MkdirAll(tmpDir, 0o750); err != nil {
			return Result{}, false, err
		}
		if r, err = git.PlainInitWithOptions(tmpDir, &git.PlainInitOptions{
			Bare: true, InitOptions: git.InitOptions{DefaultBranch: MainRef},
		}); err != nil {
			return Result{}, false, err
		}
		req := opt.SnapshotCommit
		req.Base, req.Changes = "", nil
		for _, p := range sortedKeys(files) {
			req.Changes = append(req.Changes, Change{Path: p, Op: OpCreate, Content: files[p]})
		}
		if res, err = s.commit(r, tmpDir, req, true); err != nil {
			return Result{}, false, err
		}
		snapshot = true
	} else {
		// Keep only what the history reaches: objects that are part of the
		// pack but of no revision were never checked and must not be
		// readable later (e.g. an oversized blob behind a crafted commit).
		clean, err := os.MkdirTemp(s.tmp, "import-"+idea+"-")
		if err != nil {
			return Result{}, false, err
		}
		defer os.RemoveAll(clean)
		dst, err := git.PlainInitWithOptions(clean, &git.PlainInitOptions{
			Bare: true, InitOptions: git.InitOptions{DefaultBranch: MainRef},
		})
		if err != nil {
			return Result{}, false, err
		}
		hashes, err := reachable(r, tip)
		if err != nil {
			return Result{}, false, fmt.Errorf("%w: %v", ErrInvalidBundle, err)
		}
		for _, h := range hashes {
			obj, err := r.Storer.EncodedObject(plumbing.AnyObject, h)
			if err != nil {
				return Result{}, false, fmt.Errorf("%w: missing object %s", ErrInvalidBundle, h)
			}
			if _, err := dst.Storer.SetEncodedObject(obj); err != nil {
				return Result{}, false, err
			}
		}
		os.RemoveAll(tmpDir)
		r, tmpDir = dst, clean
		if err := updateRef(tmpDir, MainRef, plumbing.ZeroHash, tip); err != nil {
			return Result{}, false, err
		}
		c, err := r.CommitObject(tip)
		if err != nil {
			return Result{}, false, err
		}
		if files, err = revisionFiles(r, c.TreeHash, opt); err != nil {
			return Result{}, false, err
		}
	}
	if opt.Prepare != nil {
		followUp, err := opt.Prepare(files)
		if err != nil {
			return Result{}, false, err
		}
		if followUp != nil {
			followUp.Base = res.Commit
			if res, err = s.commit(r, tmpDir, *followUp, false); err != nil {
				return Result{}, false, err
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o750); err != nil {
		return Result{}, false, err
	}
	if err := s.sync(tmpDir); err != nil {
		return Result{}, false, err
	}
	if err := os.Rename(tmpDir, dir); err != nil {
		return Result{}, false, err
	}
	return res, snapshot, s.sync(filepath.Dir(dir))
}

// revisionFiles reads all files of a tree within the limits.
func revisionFiles(r *git.Repository, tree plumbing.Hash, opt ImportOptions) (map[string][]byte, error) {
	flat, err := flatten(r, tree)
	if err != nil {
		return nil, err
	}
	if opt.MaxFiles > 0 && len(flat) > opt.MaxFiles {
		return nil, fmt.Errorf("%w: more than %d files", ErrInvalidBundle, opt.MaxFiles)
	}
	out := make(map[string][]byte, len(flat))
	for p, h := range flat {
		if opt.MaxFileBytes > 0 {
			if n, err := r.Storer.EncodedObjectSize(h); err != nil || n > opt.MaxFileBytes {
				return nil, fmt.Errorf("%w: %s is larger than %d bytes", ErrInvalidBundle, p, opt.MaxFileBytes)
			}
		}
		b, err := readBlob(r, h)
		if err != nil {
			return nil, err
		}
		if opt.MaxFileBytes > 0 && int64(len(b)) > opt.MaxFileBytes {
			return nil, fmt.Errorf("%w: %s is larger than %d bytes", ErrInvalidBundle, p, opt.MaxFileBytes)
		}
		out[p] = b
	}
	return out, nil
}

func sortedKeys(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// MaxPackObjects bounds the objects of an imported pack. go-git allocates
// its index for the count in the pack header before reading any object, so
// a crafted header of a few bytes would otherwise exhaust the memory.
const MaxPackObjects = 500_000

// checkPackHeader validates the pack header without consuming it.
func checkPackHeader(br *bufio.Reader) error {
	h, err := br.Peek(12)
	if err != nil {
		return fmt.Errorf("%w: truncated pack", ErrInvalidBundle)
	}
	if string(h[:4]) != "PACK" {
		return fmt.Errorf("%w: missing pack data", ErrInvalidBundle)
	}
	if v := binary.BigEndian.Uint32(h[4:8]); v != 2 && v != 3 {
		return fmt.Errorf("%w: unsupported pack version %d", ErrInvalidBundle, v)
	}
	if n := binary.BigEndian.Uint32(h[8:12]); n > MaxPackObjects {
		return fmt.Errorf("%w: %d objects (at most %d)", ErrInvalidBundle, n, MaxPackObjects)
	}
	return nil
}

// readBundleHeader parses a v2 or v3 bundle header and returns the commit
// to import: refs/heads/main, refs/heads/master, HEAD or the only branch.
func readBundleHeader(br *bufio.Reader) (plumbing.Hash, error) {
	line, err := readLine(br)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if line != "# v2 git bundle" && line != "# v3 git bundle" {
		return plumbing.ZeroHash, fmt.Errorf("%w: not a git bundle", ErrInvalidBundle)
	}
	refs := map[string]plumbing.Hash{}
	var branches []string
	for i := 0; ; i++ {
		if i > 1000 {
			return plumbing.ZeroHash, fmt.Errorf("%w: too many header lines", ErrInvalidBundle)
		}
		line, err := readLine(br)
		if err != nil {
			return plumbing.ZeroHash, err
		}
		if line == "" {
			break
		}
		switch {
		case strings.HasPrefix(line, "@"):
			if line != "@object-format=sha1" && !strings.HasPrefix(line, "@filter") {
				return plumbing.ZeroHash, fmt.Errorf("%w: unsupported capability %q", ErrInvalidBundle, line)
			}
			if strings.HasPrefix(line, "@filter") {
				return plumbing.ZeroHash, fmt.Errorf("%w: partial bundles are not supported", ErrInvalidBundle)
			}
		case strings.HasPrefix(line, "-"):
			return plumbing.ZeroHash, fmt.Errorf("%w: incremental bundles (prerequisites) are not supported", ErrInvalidBundle)
		default:
			h, name, ok := strings.Cut(line, " ")
			if !ok || len(h) != 40 || !isHex(h) {
				return plumbing.ZeroHash, fmt.Errorf("%w: malformed ref line", ErrInvalidBundle)
			}
			refs[name] = plumbing.NewHash(h)
			if strings.HasPrefix(name, "refs/heads/") {
				branches = append(branches, name)
			}
		}
	}
	for _, name := range []string{"refs/heads/main", "refs/heads/master", "HEAD"} {
		if h, ok := refs[name]; ok {
			return h, nil
		}
	}
	if len(branches) == 1 {
		return refs[branches[0]], nil
	}
	return plumbing.ZeroHash, fmt.Errorf("%w: no main branch found", ErrInvalidBundle)
}

func readLine(br *bufio.Reader) (string, error) {
	line, err := br.ReadString('\n')
	if err != nil {
		return "", fmt.Errorf("%w: truncated header", ErrInvalidBundle)
	}
	if len(line) > 1024 {
		return "", fmt.Errorf("%w: header line too long", ErrInvalidBundle)
	}
	return strings.TrimSuffix(line, "\n"), nil
}

// validateHistory checks every commit reachable from tip: linear history,
// safe trees, and the file limits in every revision.
func validateHistory(r *git.Repository, tip plumbing.Hash, opt ImportOptions) error {
	sizes := map[plumbing.Hash]int64{}
	h := tip
	for n := 0; ; n++ {
		if n > 100000 {
			return fmt.Errorf("%w: history too long", ErrInvalidBundle)
		}
		c, err := r.CommitObject(h)
		if err != nil {
			return fmt.Errorf("%w: missing commit %s", ErrInvalidBundle, h)
		}
		if len(c.ParentHashes) > 1 {
			return fmt.Errorf("%w: merge commit %s, only linear history is supported", ErrInvalidBundle, short(h))
		}
		flat, err := flatten(r, c.TreeHash)
		if err != nil {
			return fmt.Errorf("%w: commit %s: %v", ErrInvalidBundle, short(h), err)
		}
		if opt.MaxFiles > 0 && len(flat) > opt.MaxFiles {
			return fmt.Errorf("%w: commit %s has more than %d files", ErrInvalidBundle, short(h), opt.MaxFiles)
		}
		if opt.MaxFileBytes > 0 {
			for p, bh := range flat {
				size, ok := sizes[bh]
				if !ok {
					size, err = r.Storer.EncodedObjectSize(bh)
					if err != nil {
						return fmt.Errorf("%w: commit %s: missing object for %s", ErrInvalidBundle, short(h), p)
					}
					sizes[bh] = size
				}
				if size > opt.MaxFileBytes {
					return fmt.Errorf("%w: commit %s: %s is larger than %d bytes", ErrInvalidBundle, short(h), p, opt.MaxFileBytes)
				}
			}
		}
		if len(c.ParentHashes) == 0 {
			return nil
		}
		h = c.ParentHashes[0]
	}
}

func short(h plumbing.Hash) string { return h.String()[:8] }

type limitReader struct {
	r        io.Reader
	n        int64
	exceeded bool
}

func (l *limitReader) Read(p []byte) (int, error) {
	if l.n <= 0 {
		l.exceeded = true
		return 0, fmt.Errorf("%w: size limit exceeded", ErrInvalidBundle)
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= int64(n)
	return n, err
}
