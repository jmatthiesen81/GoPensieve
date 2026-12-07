-- Search index derived from Git (docs/en/storage.md). Everything here can be
-- rebuilt from the repositories; workspace assignment always comes from
-- idea_registry. Every query must restrict to authorized ideas before
-- ranking, paging, snippets or counts.

CREATE TABLE ideas_index (
    idea_id         TEXT PRIMARY KEY REFERENCES idea_registry (id) ON DELETE CASCADE,
    workspace_id    TEXT NOT NULL,
    title           TEXT NOT NULL,
    slug            TEXT NOT NULL,
    summary         TEXT NOT NULL,
    status          TEXT NOT NULL,
    tags            TEXT NOT NULL,                 -- JSON array
    open_questions  INTEGER NOT NULL DEFAULT 0,
    documents       INTEGER NOT NULL DEFAULT 0,
    updated_at      TEXT NOT NULL,                 -- time of the head commit
    indexed_commit  TEXT NOT NULL,
    FOREIGN KEY (workspace_id, idea_id) REFERENCES idea_registry (workspace_id, id) ON DELETE CASCADE
) STRICT;

CREATE INDEX ideas_index_ws ON ideas_index (workspace_id, updated_at);

CREATE TABLE relations_index (
    workspace_id  TEXT NOT NULL,
    source_id     TEXT NOT NULL REFERENCES idea_registry (id) ON DELETE CASCADE,
    target_id     TEXT NOT NULL,
    type          TEXT NOT NULL,
    PRIMARY KEY (source_id, target_id, type)
) STRICT;

CREATE INDEX relations_index_target ON relations_index (target_id);

CREATE TABLE documents_index (
    id            INTEGER PRIMARY KEY,
    workspace_id  TEXT NOT NULL,
    idea_id       TEXT NOT NULL REFERENCES idea_registry (id) ON DELETE CASCADE,
    path          TEXT NOT NULL,
    commit_id     TEXT NOT NULL,
    title         TEXT NOT NULL,
    body          TEXT NOT NULL,                   -- original text for snippets
    title_folded  TEXT NOT NULL,                   -- folded for search (ß→ss, ä→ae …)
    body_folded   TEXT NOT NULL,
    UNIQUE (idea_id, path)
) STRICT;

CREATE INDEX documents_index_ws ON documents_index (workspace_id, idea_id);

-- Word search with ranking and prefix queries.
CREATE VIRTUAL TABLE documents_fts USING fts5(
    title_folded, body_folded,
    content = 'documents_index', content_rowid = 'id',
    tokenize = 'unicode61 remove_diacritics 2',
    prefix = '2 3 4'
);

-- Parts of words: German compounds ("Zugriff" finds "Zugriffsverwaltung").
CREATE VIRTUAL TABLE documents_fts_trigram USING fts5(
    title_folded, body_folded,
    content = 'documents_index', content_rowid = 'id',
    tokenize = 'trigram remove_diacritics 1'
);

CREATE TRIGGER documents_index_ai AFTER INSERT ON documents_index BEGIN
    INSERT INTO documents_fts(rowid, title_folded, body_folded) VALUES (new.id, new.title_folded, new.body_folded);
    INSERT INTO documents_fts_trigram(rowid, title_folded, body_folded) VALUES (new.id, new.title_folded, new.body_folded);
END;

CREATE TRIGGER documents_index_ad AFTER DELETE ON documents_index BEGIN
    INSERT INTO documents_fts(documents_fts, rowid, title_folded, body_folded) VALUES ('delete', old.id, old.title_folded, old.body_folded);
    INSERT INTO documents_fts_trigram(documents_fts_trigram, rowid, title_folded, body_folded) VALUES ('delete', old.id, old.title_folded, old.body_folded);
END;

CREATE TRIGGER documents_index_au AFTER UPDATE ON documents_index BEGIN
    INSERT INTO documents_fts(documents_fts, rowid, title_folded, body_folded) VALUES ('delete', old.id, old.title_folded, old.body_folded);
    INSERT INTO documents_fts_trigram(documents_fts_trigram, rowid, title_folded, body_folded) VALUES ('delete', old.id, old.title_folded, old.body_folded);
    INSERT INTO documents_fts(rowid, title_folded, body_folded) VALUES (new.id, new.title_folded, new.body_folded);
    INSERT INTO documents_fts_trigram(rowid, title_folded, body_folded) VALUES (new.id, new.title_folded, new.body_folded);
END;
