# Web interface

A fast, responsive, read-only interface in the colors of the logo. People read ideas, documents,
history and diffs, manage accounts and workspaces, and import or export ideas. Content is never edited
in the browser.

## Views

| View                           | Content                                                                                                    |
| ------------------------------ | ---------------------------------------------------------------------------------------------------------- |
| Sign-in, registration, MFA     | Sign-in, registration according to the mode, verification, password reset, invitations, language choice    |
| Workspaces                     | Personal and team workspaces with role and counts; create a team                                           |
| Dashboard                      | Ideas by status, recently changed ideas, activity, open questions, how to connect MCP clients              |
| Ideas                          | Search, filters by status and tag, sorting, pagination; notice while the index catches up                  |
| Idea                           | Title, summary, status, tags, relations, document tree, decisions, questions, progress, download           |
| Document                       | Rendered Markdown with table of contents, frontmatter, source view, historical versions                    |
| History                        | Commits with time, author, client, model, message and statistics, 30 per page; imported commits are marked |
| Changeset                      | Unified or side-by-side diff; large diffs are shortened with a link to the full file diff                  |
| Decisions, questions, progress | Overviews derived from the structured documents                                                            |
| Team and settings              | Members, roles, invitations, restricted ideas, quotas, import, export, ownership, deletion                 |
| Access                         | Restriction and concept permissions of one idea                                                            |
| Import                         | Upload of bundles and ZIP files, result with all notes                                                     |
| Account                        | Authorized MCP clients, sessions, MFA, password, language, data export, account deletion                   |
| My exports                     | Running and finished exports, download                                                                     |
| Administration                 | Accounts, invitations, suspicious sign-ins, pending deletions, system state, reindex                       |

`gopensieve demo` shows every view with sample data and without storage (`make demo`).

## Design rules

- Brand colors cyan `#10f3f9`, lavender `#c9a7f5`, pink `#fc60bc`, navy `#041733`; light, dark and
  system color scheme ([assets/brand](../../assets/brand/README.md)).
- Keyboard operation, visible focus, skip link, sufficient contrast in both schemes; diffs are
  understandable without color (signs and screen reader labels). Every page reaches 100 in the
  Lighthouse accessibility audit.
- Mobile navigation; sticky header.
- Strict Content Security Policy without inline scripts or styles; no external resources at runtime.
- Markdown without raw HTML, sanitized; external images become links; no scripts or frames.
  Relative links resolve to repository documents; links in a historical view stay in that commit.
- Pending exports refresh only their list (no page reload), so focus and screen readers are not
  disturbed.
- All pages are marked `noindex`.

## Languages

English (default) and German are complete; further languages need no code change.

- Everything visible is translated: pages, errors and form validation, sign-in and consent pages,
  mails, statuses, date, number and size formats, relative times.
- Language choice: account setting → cookie (switch on every page) → `Accept-Language` →
  `APP_DEFAULT_LOCALE` → English. Mails use the recipient's language; invitations to people without
  an account use the inviter's language.
- Catalogs: `internal/i18n/locales/en.json` (reference) and `de.json`, embedded in the binary, with
  plural forms (`.one`, `.other`) and named placeholders ([ADR 0010](adr/0010-translations.md)).
- Tests fail if a key is missing in a language, a key is unused, placeholders differ, or a page
  renders a missing translation.
- Not translated: content (ideas stay in the language they were written in), MCP tool names,
  descriptions and error codes, because they address models and programs.

---

[Index](index.md) · [Deutsch](../de/web.md)
