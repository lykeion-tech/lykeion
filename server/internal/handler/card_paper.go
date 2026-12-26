package handler

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/coresearch"
	"lykeion/server/internal/paperdraft"
	"lykeion/server/internal/records"
	"lykeion/server/internal/report"
	"lykeion/server/internal/review"
	"lykeion/server/internal/sources"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

var paperFigureTypes = map[string]bool{"image/png": true, "image/jpeg": true, "application/pdf": true}

// cardPaper drafts a Cowrite paper from a finished study's report. The caller
// becomes the project's sole owner; no agent runs. It is routed outside the
// workspace-scoped group and opens its own transactions so that blob reads
// and writes run outside any database transaction.
func (h *H) cardPaper(w http.ResponseWriter, r *http.Request) {
	id, ok := cardID(w, r)
	if !ok {
		return
	}
	var in struct {
		Template   string `json:"template"`
		ReportFile bool   `json:"report_file"`
	}
	if err := readJSON(r, &in); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusUnprocessableEntity, "invalid request body")
		return
	}
	if in.Template == "" {
		in.Template = "arxiv"
	}
	tmpl, err := coresearch.TemplateByID(in.Template)
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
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
	rep, srcs, figures, notes, figureBlobs := sp.rep, sp.srcs, sp.figures, sp.notes, sp.blobs
	draft := paperdraft.Draft(paperdraft.Input{Report: rep, Template: tmpl.Files["main.tex"], Figures: figures, Sources: srcs, Notes: notes,
		Style: paperdraft.StyleFor(tmpl.ID)})

	var paths []string
	var uploads []coresearch.UploadBlob
	text := func(path, body string) {
		paths = append(paths, path)
		uploads = append(uploads, coresearch.UploadBlob{SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(body))), Body: strings.NewReader(body), Size: int64(len(body))})
	}
	text("main.tex", draft.MainTex)
	if draft.Bib != "" {
		text("references.bib", draft.Bib)
	}
	if in.ReportFile {
		text(fmt.Sprintf("reports/study-%d.md", rep.Number), paperdraft.ReportMarkdown(rep, draft.Keys, figures, draft.FigurePaths))
	}
	for _, f := range figures {
		if p, ok := draft.FigurePaths[f.Key]; ok {
			paths = append(paths, p)
			uploads = append(uploads, figureBlobs[f.Key])
		}
	}
	name := []rune(strings.TrimSpace(rep.Title))
	name = name[:min(120, len(name))]
	if len(name) == 0 {
		name = []rune("Paper")
	}
	var out struct {
		ProjectID      uuid.UUID `json:"project_id"`
		ConversationID uuid.UUID `json:"conversation_id"`
	}
	err = coresearch.WithBlobs(r.Context(), h.Store, h.Blobs, ws, who, uploads, func() error {
		return h.coresearchSaveTx(r, ws, func(tx *store.Tx) error {
			ctx := r.Context()
			p, e := tx.Q.CreateCoresearchProject(ctx, string(name))
			if e != nil {
				return e
			}
			if e = tx.Q.SetCoresearchProjectMode(ctx, db.SetCoresearchProjectModeParams{ID: p, Mode: "cowrite"}); e != nil {
				return e
			}
			if e = tx.Q.SetCoresearchProjectSource(ctx, db.SetCoresearchProjectSourceParams{SourceCardID: id, ID: p}); e != nil {
				return e
			}
			for i, path := range paths {
				if _, e = coresearch.SaveVersion(ctx, tx, coresearch.SaveIn{Workspace: ws, Project: p, Author: &who, Path: path, Sha256: uploads[i].SHA256, Size: uploads[i].Size}); e != nil {
					return e
				}
			}
			chat, e := tx.Q.CreateCoresearchChat(ctx, db.CreateCoresearchChatParams{WorkspaceID: ws, ProjectID: p, OwnerID: who, Cli: "claude", Mode: "cowrite"})
			if e != nil {
				return e
			}
			if e = tx.Q.LockAristotleOwner(ctx); e != nil {
				return e
			}
			a, e := tx.Q.EnsureAristotle(ctx)
			if e != nil {
				return e
			}
			c, e := tx.Q.CreateCoresearchConversation(ctx, db.CreateCoresearchConversationParams{AgentID: a.ID, ProjectID: p, ChatID: chat.ID, Title: string(name)})
			if e != nil {
				return e
			}
			out.ProjectID, out.ConversationID = p, c.ID
			return tx.Emit(ctx, "coresearch.project.created", nil, store.User(who), map[string]any{"project_id": p})
		})
	})
	if coresearchAnswer(w, r, err) {
		writeJSON(w, http.StatusCreated, out)
	}
}

// studyPaper is a finished study's report with the sources and figures a
// paper draws on.
type studyPaper struct {
	rep     report.Report
	srcs    []paperdraft.Source
	figures []paperdraft.Figure
	blobs   map[string]coresearch.UploadBlob
	notes   []string
}

// loadStudyPaper reads the card's report, cited sources and figure blobs. It
// answers 404 or 409 itself; false means the response was written.
func (h *H) loadStudyPaper(w http.ResponseWriter, r *http.Request, ws, card uuid.UUID) (studyPaper, bool) {
	var rep report.Report
	var recs []db.Record
	noReport := false
	err := h.memberTx(r, ws, false, func(tx *store.Tx) error {
		card, err := tx.Q.GetCard(r.Context(), db.GetCardParams{WorkspaceID: ws, ID: card})
		if err != nil {
			return err
		}
		if err := refuseProof(card, "A proof has no report to draft a paper from."); err != nil {
			return err
		}
		has, err := report.Has(r.Context(), tx, card)
		if err != nil || !has {
			noReport = true
			return err
		}
		input, err := report.Load(r.Context(), tx, card)
		if err != nil {
			return err
		}
		recs, rep = input.Records, report.Build(input)
		return nil
	})
	if !answer(w, r, err) {
		return studyPaper{}, false
	}
	if noReport {
		writeErr(w, http.StatusConflict, "this study has no report")
		return studyPaper{}, false
	}
	if rep.Extras == "pending" {
		writeErr(w, http.StatusConflict, "the report is still processing")
		return studyPaper{}, false
	}

	// Titles come from a copy: Draft matches citations on the paper id labels.
	labels := rep
	labels.Nodes = slices.Clone(rep.Nodes)
	h.resolveReportPaperTitles(r.Context(), &labels, recs)
	titles := map[string]string{}
	for _, n := range labels.Nodes {
		if n.PaperID != "" && n.Label != n.PaperID {
			titles[n.PaperID] = n.Label
		}
	}
	var srcs []paperdraft.Source
	var figures []paperdraft.Figure
	var notes []string
	figureBlobs := map[string]coresearch.UploadBlob{}
	for _, rec := range recs {
		if rec.SupersededAt != nil {
			continue
		}
		switch rec.Kind {
		case review.KindPaper:
			p := records.Body[review.PaperBody](rec)
			if strings.TrimSpace(p.ID) != "" {
				srcs = append(srcs, paperdraft.Source{ID: p.ID, Title: titles[p.ID], Text: p.Text})
			}
		case "output":
			var meta struct {
				Name        string `json:"name"`
				ContentType string `json:"content_type"`
			}
			if json.Unmarshal(rec.Body, &meta) != nil || rec.BlobKey == "" || !paperFigureTypes[meta.ContentType] {
				continue
			}
			blob, err := h.paperFigure(r.Context(), rec.BlobKey)
			if err != nil {
				notes = append(notes, "figure "+meta.Name+" was not copied")
				continue
			}
			figureBlobs[rec.Key] = blob
			figures = append(figures, paperdraft.Figure{Key: rec.Key, Name: meta.Name, ContentType: meta.ContentType, Size: blob.Size})
		}
	}
	h.citeSources(r.Context(), srcs)
	return studyPaper{rep: rep, srcs: srcs, figures: figures, blobs: figureBlobs, notes: notes}, true
}

// paperFigure hashes an output's blob in one streaming pass, refusing one
// over coresearch.MaxFileBytes, and answers an upload that reopens the blob
// when WithBlobs copies it, so no figure is held in memory.
func (h *H) paperFigure(ctx context.Context, key string) (coresearch.UploadBlob, error) {
	rc, err := h.Blobs.Get(ctx, key)
	if err != nil {
		return coresearch.UploadBlob{}, err
	}
	defer rc.Close()
	sum := sha256.New()
	n, err := io.Copy(sum, io.LimitReader(rc, coresearch.MaxFileBytes+1))
	if err == nil && n > coresearch.MaxFileBytes {
		err = errors.New("figure too large")
	}
	open := func() (io.ReadCloser, error) { return h.Blobs.Get(ctx, key) }
	return coresearch.UploadBlob{SHA256: fmt.Sprintf("%x", sum.Sum(nil)), Size: n, Open: open}, err
}

// citer is the part of sources.Lookup that returns bibliographic details.
// The engine's Sources is an interface its test fakes implement without it.
type citer interface {
	Cite(ctx context.Context, id string) (sources.Doc, error)
}

// citeSources fills authors, year, venue, volume, issue and pages from the
// paper lookup. A source the lookup cannot answer in time keeps its title.
func (h *H) citeSources(ctx context.Context, list []paperdraft.Source) {
	var c citer
	if h.Engine != nil && h.Engine.Sources != nil {
		c, _ = h.Engine.Sources.(citer)
	}
	if c == nil || len(list) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(4, len(list)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				d, err := c.Cite(ctx, list[i].ID)
				if err != nil {
					continue
				}
				s := &list[i]
				if s.Title == "" {
					s.Title = strings.TrimSpace(d.Title)
				}
				s.Year, s.Authors = d.Year, d.Biblio.Authors
				s.Venue, s.Volume, s.Issue, s.Pages = d.Biblio.Venue, d.Biblio.Volume, d.Biblio.Issue, d.Biblio.Pages
			}
		}()
	}
	for i := range list {
		select {
		case jobs <- i:
		case <-ctx.Done():
		}
	}
	close(jobs)
	wg.Wait()
}
