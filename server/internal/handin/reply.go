package handin

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
)

// ReplyNeeds says whether the answer calls for more work on the study.
var ReplyNeeds = []string{"none", "reopen", "redo", "new_study"}

// ReplyHandIn is what a reply run hands in: an answer to the owner's
// follow-up messages, and whether more work is needed.
type ReplyHandIn struct {
	Status string   `json:"status"` // done | could_not_do
	Reason *string  `json:"reason"`
	Answer string   `json:"answer"`
	Needs  string   `json:"needs"`
	Cites  []string `json:"cites"`
}

func replySchema() string {
	return strictSchema(
		"status", enum("done", "could_not_do"),
		"reason", nullStr(),
		"answer", str(),
		"needs", enum(ReplyNeeds...),
		"cites", list(str()))
}

// ParseReply decodes a reply run's hand-in strictly and lists what is wrong with it.
func ParseReply(raw []byte) (ReplyHandIn, []string) {
	var h ReplyHandIn
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		return h, []string{"the hand-in is not one JSON object"}
	}
	var probs []string
	var allowed struct{ Properties map[string]any }
	_ = json.Unmarshal([]byte(Schema(ReplyRun)), &allowed)
	for key := range keys {
		if _, ok := allowed.Properties[key]; !ok {
			probs = append(probs, key+": not a field of this hand-in")
		}
	}
	if len(probs) > 0 {
		slices.Sort(probs)
		return h, probs
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&h); err != nil {
		return h, []string{"the hand-in does not match its shape: " + err.Error()}
	}
	if h.Status != "done" && h.Status != "could_not_do" {
		probs = append(probs, "status: must be done or could_not_do")
	}
	if h.Status == "could_not_do" && strings.TrimSpace(deref(h.Reason)) == "" {
		probs = append(probs, "reason: say what blocked the reply")
	}
	if h.Status == "done" && strings.TrimSpace(h.Answer) == "" {
		probs = append(probs, "answer: write the reply")
	}
	if !slices.Contains(ReplyNeeds, h.Needs) {
		probs = append(probs, "needs: must be one of "+strings.Join(ReplyNeeds, ", "))
	}
	return h, probs
}
