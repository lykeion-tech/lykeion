package handler

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"lykeion/server/internal/coresearch"
	"lykeion/server/internal/paperdraft"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// paperAddBeforeSave lets a test change the project between the read and
// the save. It is nil in production.
var paperAddBeforeSave func()

// cardPaperAdd adds a finished study's report, figures and references to an
// existing Cowrite paper the caller can open, and answers the caller's Cowrite
// conversation in it, creating one if needed. No agent runs. Like cardPaper it
// opens its own transactions so blob reads and writes run outside them.
func (h *H) cardPaperAdd(w http.ResponseWriter, r *http.Request) {
	id, ok := cardID(w, r)
	if !ok {
		return
	}
	who := user(r)
	ws, err := uuid.Parse(r.Header.Get("X-Workspace-ID"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "workspace not found")
		return
	}
	sp, ok := h.loadStudyPaper(w, r, ws, id)
	if !ok {
		return
	}
	n := sp.rep.Number
	reportPath := fmt.Sprintf("reports/study-%d.md", n)
	// Only the references and figure paths are used; main.tex is discarded.
	draft := paperdraft.Draft(paperdraft.Input{Report: sp.rep, Figures: sp.figures, Sources: sp.srcs, Notes: sp.notes,
		Style: paperdraft.StyleFor("arxiv"), FigureDir: fmt.Sprintf("figures/study-%d", n)})

	var out struct {
		ProjectID      uuid.UUID `json:"project_id"`
		ConversationID uuid.UUID `json:"conversation_id"`
	}
	// The bib is saved against the version read; a concurrent save retries.
	for attempt := 1; ; attempt++ {
		var bibN int32
		var bibKey string
		err = h.memberTx(r, ws, false, func(tx *store.Tx) error {
			project, e := coresearchProject(r, tx, ws, who, false, false)
			if e != nil {
				return e
			}
			if project.Mode != "cowrite" {
				return pgx.ErrNoRows
			}
			if project.ArchivedAt != nil {
				return coresearch.ErrArchived
			}
			bibN, bibKey, e = paperFileHead(r.Context(), tx, ws, project.ID, "references.bib")
			return e
		})
		if !coresearchAnswer(w, r, err) {
			return
		}
		existing := ""
		if bibKey != "" {
			if existing, err = h.readPaperText(r.Context(), bibKey); err != nil {
				fail(w, r, err)
				return
			}
		}
		bib, keys := paperdraft.MergeBib(existing, draft.Entries)

		var paths []string
		var uploads []coresearch.UploadBlob
		text := func(path, body string) {
			paths = append(paths, path)
			uploads = append(uploads, coresearch.UploadBlob{SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(body))), Body: strings.NewReader(body), Size: int64(len(body))})
		}
		text(reportPath, paperdraft.ReportMarkdown(sp.rep, keys, sp.figures, draft.FigurePaths))
		for _, f := range sp.figures {
			if p, ok := draft.FigurePaths[f.Key]; ok {
				paths = append(paths, p)
				uploads = append(uploads, sp.blobs[f.Key])
			}
		}
		if bib != existing {
			text("references.bib", bib)
		}
		if paperAddBeforeSave != nil {
			paperAddBeforeSave()
		}
		err = coresearch.WithBlobs(r.Context(), h.Store, h.Blobs, ws, who, uploads, func() error {
			return h.coresearchSaveTx(r, ws, func(tx *store.Tx) error {
				ctx := r.Context()
				p, e := coresearchProject(r, tx, ws, who, true, false)
				if e != nil {
					return e
				}
				if p.Mode != "cowrite" {
					return pgx.ErrNoRows
				}
				for i, path := range paths {
					base := bibN
					if path != "references.bib" {
						if base, _, e = paperFileHead(ctx, tx, ws, p.ID, path); e != nil {
							return e
						}
					}
					if _, e = coresearch.SaveVersion(ctx, tx, coresearch.SaveIn{Workspace: ws, Project: p.ID, Author: &who, Path: path, Sha256: uploads[i].SHA256, Size: uploads[i].Size, Base: int(base)}); e != nil {
						return e
					}
				}
				c, e := tx.Q.LatestCowriteConversation(ctx, p.ID)
				if errors.Is(e, pgx.ErrNoRows) {
					c, e = createPaperConversation(ctx, tx, ws, who, p)
				}
				if e != nil {
					return e
				}
				out.ProjectID, out.ConversationID = p.ID, c.ID
				return nil
			})
		})
		if errors.As(err, new(coresearch.ErrStale)) {
			if attempt < 3 {
				continue
			}
			writeErr(w, http.StatusConflict, "the paper's references changed; try again")
			return
		}
		if coresearchAnswer(w, r, err) {
			writeJSON(w, http.StatusOK, out)
		}
		return
	}
}

// paperFileHead answers a project file's head version number and blob key,
// or zero and "" when the file does not exist.
func paperFileHead(ctx context.Context, tx *store.Tx, ws, project uuid.UUID, path string) (int32, string, error) {
	f, err := tx.Q.CoresearchFileByPath(ctx, db.CoresearchFileByPathParams{WorkspaceID: ws, ProjectID: project, Path: path})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, "", nil
	}
	if err != nil {
		return 0, "", err
	}
	v, err := tx.Q.CoresearchFileHead(ctx, db.CoresearchFileHeadParams{WorkspaceID: ws, FileID: f.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, "", nil
	}
	return v.N, v.BlobKey, err
}

func (h *H) readPaperText(ctx context.Context, key string) (string, error) {
	rc, err := h.Blobs.Get(ctx, key)
	if err != nil {
		return "", err
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, coresearch.MaxFileBytes))
	return string(b), err
}

// createPaperConversation gives the caller a Cowrite chat and Aristotle
// conversation in the project, as cardPaper does for a new paper.
func createPaperConversation(ctx context.Context, tx *store.Tx, ws, who uuid.UUID, p db.CoresearchProject) (db.CoresearchConversation, error) {
	chat, err := tx.Q.CreateCoresearchChat(ctx, db.CreateCoresearchChatParams{WorkspaceID: ws, ProjectID: p.ID, OwnerID: who, Cli: "claude", Mode: "cowrite"})
	if err != nil {
		return db.CoresearchConversation{}, err
	}
	if err = tx.Q.LockAristotleOwner(ctx); err != nil {
		return db.CoresearchConversation{}, err
	}
	a, err := tx.Q.EnsureAristotle(ctx)
	if err != nil {
		return db.CoresearchConversation{}, err
	}
	c, err := tx.Q.CreateCoresearchConversation(ctx, db.CreateCoresearchConversationParams{AgentID: a.ID, ProjectID: p.ID, ChatID: chat.ID, Title: p.Name})
	if err != nil {
		return db.CoresearchConversation{}, err
	}
	return c, tx.Emit(ctx, "coresearch.chat.created", nil, store.User(who), map[string]any{"project_id": p.ID, "chat_id": chat.ID})
}
