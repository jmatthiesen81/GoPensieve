package app

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopensieve/internal/adminsock"
	"gopensieve/internal/config"
	"gopensieve/internal/instancelock"
	"gopensieve/internal/service"
	"gopensieve/internal/storage/sqlitedb"
)

// Backup and restore (docs/en/operations.md). A backup is one tar.gz archive with
// the database (consistent online copy), all Git repositories, the secret
// key and the deletion journal. Writes pause while it is taken, so
// database and repositories match. Restore runs offline, keeps the data it
// replaces, merges the deletion journal and rebuilds the search index.

// BackupFormat identifies backup archives.
const BackupFormat = "gopensieve-backup"

// BackupManifest is manifest.json inside a backup.
type BackupManifest struct {
	Format    string    `json:"format"`
	Version   int       `json:"version"`
	Software  string    `json:"software"`
	Schema    int       `json:"schema"`
	CreatedAt time.Time `json:"created_at"`
}

// Names inside the archive, independent of the configured paths.
const (
	arcManifest = "manifest.json"
	arcDB       = "database.sqlite"
	arcRepos    = "workspaces"
	arcKey      = "keys/secret.key"
	arcJournal  = "deletion-journal.jsonl"
	journalName = "deletion-journal.jsonl"
)

func (a *App) backupDir() string { return filepath.Join(a.Cfg.DataDir, "backups") }

// backup writes a complete backup into <data>/backups/<name>.tar.gz.
func (a *App) backup(ctx context.Context, name string) (string, error) {
	if name == "" || filepath.Base(name) != name || strings.HasPrefix(name, ".") {
		return "", errors.New("backup name must be a plain file name; it is written to the backups directory of the data directory")
	}
	if !strings.HasSuffix(name, ".tar.gz") {
		name += ".tar.gz"
	}
	if err := os.MkdirAll(a.backupDir(), 0o750); err != nil {
		return "", err
	}
	dst := filepath.Join(a.backupDir(), name)
	if _, err := os.Stat(dst); err == nil {
		return "", fmt.Errorf("%s already exists", dst)
	}
	tmpDir, err := os.MkdirTemp(filepath.Join(a.Cfg.DataDir, "tmp"), "backup-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)
	part := dst + ".part"
	f, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	defer os.Remove(part)

	started := time.Now()
	resume := a.Svc.PauseWrites()
	err = a.writeBackup(ctx, f, tmpDir)
	resume()
	paused := time.Since(started)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	if err := os.Rename(part, dst); err != nil {
		return "", err
	}
	st, _ := os.Stat(dst)
	a.Log.Info("backup written", "file", dst, "bytes", st.Size(), "writes_paused", paused.Round(time.Millisecond))
	return fmt.Sprintf("backup written to %s (%s, writes paused for %s)\nOn the host: volumes/gopensieve/backups/%s — copy it off this machine and encrypt it.",
		dst, humanBytes(st.Size()), paused.Round(time.Millisecond), name), nil
}

func (a *App) writeBackup(ctx context.Context, w io.Writer, tmpDir string) error {
	schema, err := a.DB.SchemaVersion(ctx)
	if err != nil {
		return err
	}
	dbCopy := filepath.Join(tmpDir, arcDB)
	if err := a.DB.Backup(ctx, dbCopy); err != nil {
		return err
	}
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	m, _ := json.MarshalIndent(BackupManifest{Format: BackupFormat, Version: 1, Software: a.Version, Schema: schema, CreatedAt: time.Now().UTC()}, "", "  ")
	if err := tarBytes(tw, arcManifest, m); err != nil {
		return err
	}
	if err := tarFile(tw, arcDB, dbCopy); err != nil {
		return err
	}
	if err := tarFile(tw, arcKey, a.Cfg.SecretKeyFile); err != nil {
		return fmt.Errorf("secret key: %w", err)
	}
	journal := filepath.Join(a.Cfg.DataDir, journalName)
	if _, err := os.Stat(journal); err == nil {
		if err := tarFile(tw, arcJournal, journal); err != nil {
			return err
		}
	}
	err = filepath.WalkDir(a.Cfg.GitPath, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(a.Cfg.GitPath, p)
		if err != nil || rel == "." {
			return err
		}
		name := arcRepos + "/" + filepath.ToSlash(rel)
		if d.IsDir() {
			return tw.WriteHeader(&tar.Header{Name: name + "/", Typeflag: tar.TypeDir, Mode: 0o750, ModTime: time.Now()})
		}
		if !d.Type().IsRegular() {
			return nil // repositories contain only regular files and directories
		}
		return tarFile(tw, name, p)
	})
	if err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func tarBytes(tw *tar.Writer, name string, b []byte) error {
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(b)), ModTime: time.Now(), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err := tw.Write(b)
	return err
}

func tarFile(tw *tar.Writer, name, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: st.Size(), ModTime: st.ModTime(), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err = io.CopyN(tw, f, st.Size())
	return err
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// Restore replaces the data of an instance with a backup. The server must
// be stopped. The replaced data is kept in <data>/pre-restore-<time>/.
func Restore(ctx context.Context, cfg *config.Config, version, file string, log *slog.Logger) (string, error) {
	if _, err := adminsock.Call(cfg.DataDir, adminsock.Request{Command: "status"}); !errors.Is(err, adminsock.ErrUnavailable) {
		return "", errors.New("the server is running; stop it first (docker compose stop gopensieve), then run the restore with docker compose run --rm")
	}
	src := file
	if !filepath.IsAbs(src) {
		src = filepath.Join(cfg.DataDir, "backups", file)
	}
	lock, err := instancelock.Acquire(cfg.DataDir, version)
	if err != nil {
		return "", err
	}
	stamp := time.Now().UTC().Format("20060102-150405")
	staging := filepath.Join(cfg.DataDir, "restore-"+stamp)
	m, err := extractBackup(ctx, src, staging)
	if err != nil {
		os.RemoveAll(staging)
		lock.Release()
		return "", err
	}
	if m.Schema > sqlitedb.LatestVersion() {
		os.RemoveAll(staging)
		lock.Release()
		return "", fmt.Errorf("the backup has database schema %d, this version supports up to %d; restore with GoPensieve %s or newer",
			m.Schema, sqlitedb.LatestVersion(), m.Software)
	}
	if err := checkDB(ctx, filepath.Join(staging, arcDB)); err != nil {
		os.RemoveAll(staging)
		lock.Release()
		return "", err
	}
	// Move the current data aside, then the backup into place.
	aside := filepath.Join(cfg.DataDir, "pre-restore-"+stamp)
	if err := os.MkdirAll(aside, 0o750); err != nil {
		lock.Release()
		return "", err
	}
	journal := filepath.Join(cfg.DataDir, journalName)
	moves := []struct{ cur, arc string }{
		{cfg.DBPath, arcDB}, {cfg.DBPath + "-wal", ""}, {cfg.DBPath + "-shm", ""},
		{cfg.GitPath, arcRepos}, {cfg.SecretKeyFile, arcKey},
	}
	for _, mv := range moves {
		if _, err := os.Stat(mv.cur); err == nil {
			if err := os.Rename(mv.cur, filepath.Join(aside, filepath.Base(mv.cur))); err != nil {
				lock.Release()
				return "", fmt.Errorf("move %s aside: %w (the current data is partly in %s)", mv.cur, err, aside)
			}
		}
	}
	for _, mv := range moves {
		if mv.arc == "" {
			continue
		}
		from := filepath.Join(staging, filepath.FromSlash(mv.arc))
		if _, err := os.Stat(from); errors.Is(err, os.ErrNotExist) {
			if mv.arc == arcRepos {
				_ = os.MkdirAll(mv.cur, 0o750)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(mv.cur), 0o750); err != nil {
			lock.Release()
			return "", err
		}
		if err := os.Rename(from, mv.cur); err != nil {
			lock.Release()
			return "", fmt.Errorf("move %s into place: %w (the replaced data is in %s)", mv.arc, err, aside)
		}
	}
	// Deletions after the backup survive the restore (AC-24).
	if cur, err := os.Stat(journal); err == nil && cur.Mode().IsRegular() {
		_ = os.Rename(journal, filepath.Join(aside, journalName))
	}
	if err := service.MergeJournalFiles(journal, filepath.Join(aside, journalName), filepath.Join(staging, arcJournal)); err != nil {
		lock.Release()
		return "", fmt.Errorf("merge deletion journal: %w", err)
	}
	os.RemoveAll(staging)
	lock.Release()

	// Start once: migrations, recovery (applies the journal), new index.
	a, err := Open(ctx, cfg, version, log)
	if err != nil {
		return "", fmt.Errorf("the backup was restored, but the instance does not open: %w (the replaced data is in %s)", err, aside)
	}
	defer a.Close()
	n, errs := a.Svc.ReindexAll(ctx)
	purged, _ := a.Svc.RunDeletions(ctx)
	return fmt.Sprintf("restored backup of %s (GoPensieve %s, schema %d)\nsearch index rebuilt: %d ideas, %d errors\ndeletions applied again: %d\n"+
		"the replaced data is kept in %s; delete it after checking the instance", m.CreatedAt.Format(time.RFC3339), m.Software, m.Schema,
		n, errs, purged, aside), nil
}

// extractBackup unpacks a backup into dir after checking every entry.
func extractBackup(ctx context.Context, src, dir string) (*BackupManifest, error) {
	f, err := os.Open(src)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("%s is not a GoPensieve backup: %w", src, err)
	}
	tr := tar.NewReader(gz)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	var m *BackupManifest
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read backup: %w", err)
		}
		name := strings.TrimSuffix(h.Name, "/")
		if !validArchivePath(name) {
			return nil, fmt.Errorf("backup contains an invalid path %q", h.Name)
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o750); err != nil {
				return nil, err
			}
		case tar.TypeReg:
			if name == arcManifest {
				b, err := io.ReadAll(io.LimitReader(tr, 1<<20))
				if err != nil {
					return nil, err
				}
				m = &BackupManifest{}
				if err := json.Unmarshal(b, m); err != nil || m.Format != BackupFormat {
					return nil, fmt.Errorf("%s is not a GoPensieve backup", src)
				}
				continue
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
				return nil, err
			}
			out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				return nil, err
			}
			_, err = io.Copy(out, tr)
			if cerr := out.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("backup contains an unsupported entry %q", h.Name)
		}
	}
	if m == nil {
		return nil, fmt.Errorf("%s has no manifest; it is not a GoPensieve backup", src)
	}
	if _, err := os.Stat(filepath.Join(dir, arcDB)); err != nil {
		return nil, errors.New("the backup contains no database")
	}
	return m, nil
}

func validArchivePath(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
		return false
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	switch {
	case name == arcManifest, name == arcDB, name == arcKey, name == "keys", name == arcJournal, name == arcRepos:
		return true
	}
	return strings.HasPrefix(name, arcRepos+"/")
}

func checkDB(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()
	var res string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&res); err != nil {
		return fmt.Errorf("the database in the backup cannot be read: %w", err)
	}
	if res != "ok" {
		return fmt.Errorf("the database in the backup is damaged: %s", res)
	}
	return nil
}
