package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"
	"strings"
	"time"
	"unicode"

	"gopensieve/internal/domain"
)

// IdeaIndex is the searchable summary of an idea at a commit.
type IdeaIndex struct {
	IdeaID        string
	WorkspaceID   string
	Title         string
	Slug          string
	Summary       string
	Status        string
	Tags          []string
	OpenQuestions int
	Documents     int
	UpdatedAt     time.Time
	IndexedCommit string
}

// DocIndex is one indexed document.
type DocIndex struct {
	Path  string
	Title string
	Body  string
}

// RelIndex is one relation from idea.yaml.
type RelIndex struct {
	Target string
	Type   string
}

// ReplaceIndex stores the complete index of one idea in one transaction.
func (s *Store) ReplaceIndex(ctx context.Context, idx IdeaIndex, docs []DocIndex, rels []RelIndex) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		tags, _ := json.Marshal(idx.Tags)
		if _, err := tx.ExecContext(ctx, `INSERT INTO ideas_index (idea_id, workspace_id, title, slug, summary, status, tags,
			open_questions, documents, updated_at, indexed_commit) VALUES (?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT (idea_id) DO UPDATE SET title = excluded.title, slug = excluded.slug, summary = excluded.summary,
			status = excluded.status, tags = excluded.tags, open_questions = excluded.open_questions, documents = excluded.documents,
			updated_at = excluded.updated_at, indexed_commit = excluded.indexed_commit`,
			idx.IdeaID, idx.WorkspaceID, idx.Title, idx.Slug, idx.Summary, idx.Status, string(tags),
			idx.OpenQuestions, idx.Documents, TS(idx.UpdatedAt), idx.IndexedCommit); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM documents_index WHERE idea_id = ?`, idx.IdeaID); err != nil {
			return err
		}
		for _, d := range docs {
			if _, err := tx.ExecContext(ctx, `INSERT INTO documents_index (workspace_id, idea_id, path, commit_id, title, body, title_folded, body_folded)
				VALUES (?,?,?,?,?,?,?,?)`, idx.WorkspaceID, idx.IdeaID, d.Path, idx.IndexedCommit, d.Title, d.Body,
				domain.Fold(d.Title), domain.Fold(d.Body)); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM relations_index WHERE source_id = ?`, idx.IdeaID); err != nil {
			return err
		}
		for _, r := range rels {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO relations_index (workspace_id, source_id, target_id, type) VALUES (?,?,?,?)`,
				idx.WorkspaceID, idx.IdeaID, r.Target, r.Type); err != nil {
				return err
			}
		}
		return nil
	})
}

// IndexedCommit returns the commit an idea was last indexed at.
func (s *Store) IndexedCommit(ctx context.Context, ideaID string) (string, error) {
	var c string
	err := s.DB.R.QueryRowContext(ctx, `SELECT indexed_commit FROM ideas_index WHERE idea_id = ?`, ideaID).Scan(&c)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return c, err
}

const idxCols = `idea_id, workspace_id, title, slug, summary, status, tags, open_questions, documents, updated_at, indexed_commit`

func scanIdx(row interface{ Scan(...any) error }) (*IdeaIndex, error) {
	var x IdeaIndex
	var tags, updated string
	if err := row.Scan(&x.IdeaID, &x.WorkspaceID, &x.Title, &x.Slug, &x.Summary, &x.Status, &tags, &x.OpenQuestions,
		&x.Documents, &updated, &x.IndexedCommit); err != nil {
		return nil, notFound(err)
	}
	_ = json.Unmarshal([]byte(tags), &x.Tags)
	x.UpdatedAt = parseTS(updated)
	return &x, nil
}

func idsJSON(ids []string) string {
	if ids == nil {
		ids = []string{}
	}
	b, _ := json.Marshal(ids)
	return string(b)
}

// IndexedIdeas returns the index rows of the given (authorized) ideas.
func (s *Store) IndexedIdeas(ctx context.Context, ids []string) (map[string]IdeaIndex, error) {
	rows, err := s.DB.R.QueryContext(ctx, `SELECT `+idxCols+` FROM ideas_index WHERE idea_id IN (SELECT value FROM json_each(?))`, idsJSON(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]IdeaIndex{}
	for rows.Next() {
		x, err := scanIdx(rows)
		if err != nil {
			return nil, err
		}
		out[x.IdeaID] = *x
	}
	return out, rows.Err()
}

// Backlinks returns relations pointing to target from the given ideas.
func (s *Store) Backlinks(ctx context.Context, fromIDs []string, target string) ([]RelIndex, error) {
	rows, err := s.DB.R.QueryContext(ctx, `SELECT source_id, type FROM relations_index
		WHERE target_id = ? AND source_id IN (SELECT value FROM json_each(?)) ORDER BY type, source_id`, target, idsJSON(fromIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RelIndex
	for rows.Next() {
		var r RelIndex
		if err := rows.Scan(&r.Target, &r.Type); err != nil { // Target holds the source here
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SearchHit is a document match of an idea.
type SearchHit struct {
	IdeaID  string
	Path    string
	Snippet string // HTML-escaped, matches wrapped in <mark>
	tier    int
	score   float64
}

// Query is a parsed search query.
type Query struct {
	Include []string // folded tokens
	Exclude []string
}

// maxQueryTerms bounds the terms of one search (cost of the FTS query).
const maxQueryTerms = 8

// ParseQuery tokenizes user input: words, -word for exclusion; everything
// else is ignored, so no FTS5 syntax ever reaches SQLite (docs/en/storage.md).
func ParseQuery(input string) Query {
	var q Query
	for _, raw := range strings.Fields(input) {
		neg := strings.HasPrefix(raw, "-")
		for _, tok := range strings.FieldsFunc(domain.Fold(raw), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
			if len([]rune(tok)) < 2 {
				continue
			}
			if len(q.Include)+len(q.Exclude) >= maxQueryTerms {
				return q // one word may split into many tokens ("a!b!c…")
			}
			if neg {
				q.Exclude = append(q.Exclude, tok)
			} else {
				q.Include = append(q.Include, tok)
			}
		}
	}
	return q
}

// Search finds documents of the authorized ideas matching q. Word matches
// rank before matches of word parts (trigram).
func (s *Store) Search(ctx context.Context, ideaIDs []string, q Query) (map[string]SearchHit, error) {
	if len(q.Include) == 0 || len(ideaIDs) == 0 {
		return map[string]SearchHit{}, nil
	}
	ids := idsJSON(ideaIDs)
	best := map[string]SearchHit{}
	consider := func(h SearchHit) {
		if cur, ok := best[h.IdeaID]; !ok || h.tier < cur.tier || (h.tier == cur.tier && h.score < cur.score) {
			best[h.IdeaID] = h
		}
	}
	word := make([]string, len(q.Include))
	for i, t := range q.Include {
		word[i] = `"` + t + `"*`
	}
	rows, err := s.DB.R.QueryContext(ctx, `SELECT d.idea_id, d.path, bm25(documents_fts, 5.0, 1.0) FROM documents_fts
		JOIN documents_index d ON d.id = documents_fts.rowid
		WHERE documents_fts MATCH ? AND d.idea_id IN (SELECT value FROM json_each(?))`, strings.Join(word, " AND "), ids)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var h SearchHit
		if err := rows.Scan(&h.IdeaID, &h.Path, &h.score); err != nil {
			rows.Close()
			return nil, err
		}
		consider(h)
	}
	rows.Close()
	var tri []string
	for _, t := range q.Include {
		if len([]rune(t)) >= 3 {
			tri = append(tri, `"`+t+`"`)
		}
	}
	if len(tri) == len(q.Include) {
		rows, err := s.DB.R.QueryContext(ctx, `SELECT d.idea_id, d.path FROM documents_fts_trigram
			JOIN documents_index d ON d.id = documents_fts_trigram.rowid
			WHERE documents_fts_trigram MATCH ? AND d.idea_id IN (SELECT value FROM json_each(?))`, strings.Join(tri, " AND "), ids)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			h := SearchHit{tier: 1}
			if err := rows.Scan(&h.IdeaID, &h.Path); err != nil {
				rows.Close()
				return nil, err
			}
			consider(h)
		}
		rows.Close()
	}
	if len(q.Exclude) > 0 && len(best) > 0 {
		excl := make([]string, len(q.Exclude))
		for i, t := range q.Exclude {
			excl[i] = `"` + t + `"*`
		}
		rows, err := s.DB.R.QueryContext(ctx, `SELECT DISTINCT d.idea_id FROM documents_fts JOIN documents_index d ON d.id = documents_fts.rowid
			WHERE documents_fts MATCH ? AND d.idea_id IN (SELECT value FROM json_each(?))`, strings.Join(excl, " OR "), ids)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err == nil {
				delete(best, id)
			}
		}
		rows.Close()
	}
	for id, h := range best {
		var title, body string
		if err := s.DB.R.QueryRowContext(ctx, `SELECT title, body FROM documents_index WHERE idea_id = ? AND path = ?`, id, h.Path).
			Scan(&title, &body); err == nil {
			h.Snippet = Snippet(body, q.Include, 220)
			best[id] = h
		}
	}
	return best, nil
}

// RankedIDs orders search hits: word matches first, then by score.
func RankedIDs(hits map[string]SearchHit) []string {
	ids := make([]string, 0, len(hits))
	for id := range hits {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := hits[ids[i]], hits[ids[j]]
		if a.tier != b.tier {
			return a.tier < b.tier
		}
		if a.score != b.score {
			return a.score < b.score
		}
		return ids[i] < ids[j]
	})
	return ids
}

// DocumentTitles returns the indexed titles of an idea's documents at the
// indexed commit, keyed by path.
func (s *Store) DocumentTitles(ctx context.Context, ideaID string) (map[string]string, string, error) {
	rows, err := s.DB.R.QueryContext(ctx, `SELECT path, title, commit_id FROM documents_index WHERE idea_id = ?`, ideaID)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out := map[string]string{}
	commit := ""
	for rows.Next() {
		var p, t string
		if err := rows.Scan(&p, &t, &commit); err != nil {
			return nil, "", err
		}
		out[p] = t
	}
	return out, commit, rows.Err()
}
