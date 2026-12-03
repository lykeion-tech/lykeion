package handin

import "testing"

func TestParseReplyAcceptsDone(t *testing.T) {
	h, probs := ParseReply([]byte(`{"status":"done","reason":null,"answer":"Because…","needs":"none","cites":["rec:1"]}`))
	if len(probs) > 0 || h.Answer != "Because…" {
		t.Fatalf("got %+v %v", h, probs)
	}
}

func TestParseReplyRejects(t *testing.T) {
	for name, raw := range map[string]string{
		"unknown key":  `{"status":"done","reason":null,"answer":"a","needs":"none","cites":[],"extra":1}`,
		"bad needs":    `{"status":"done","reason":null,"answer":"a","needs":"reopen_now","cites":[]}`,
		"empty answer": `{"status":"done","reason":null,"answer":" ","needs":"none","cites":[]}`,
		"no reason":    `{"status":"could_not_do","reason":null,"answer":"","needs":"none","cites":[]}`,
	} {
		if _, probs := ParseReply([]byte(raw)); len(probs) == 0 {
			t.Errorf("%s: no problems", name)
		}
	}
}

func TestKindForReply(t *testing.T) {
	if k, ok := KindFor("reply", "replier", "done"); k != ReplyRun || !ok {
		t.Fatalf("got %v %v", k, ok)
	}
}
