package handler

import "testing"

func TestReviewLogin(t *testing.T) {
	s := newServer(t)
	s.H.ReviewEmail, s.H.ReviewCode = "review@lab.test", "024680"
	for _, path := range []string{"/auth", "/auth/mobile"} {
		if code := s.call(t, "POST", path+"/send-code", "", "", map[string]string{"email": "Review@Lab.test"}, nil); code != 204 {
			t.Fatalf("%s send: %d", path, code)
		}
		if s.Mail.last["review@lab.test"] != "" {
			t.Fatalf("%s: an email was sent", path)
		}
		if code := s.call(t, "POST", path+"/verify-code", "", "", map[string]string{"email": "review@lab.test", "code": "024681"}, nil); code != 401 {
			t.Errorf("%s wrong code: %d", path, code)
		}
		var out struct{ Token string }
		if code := s.call(t, "POST", path+"/verify-code", "", "", map[string]string{"email": "REVIEW@lab.test", "code": "024680"}, &out); code != 200 || out.Token == "" {
			t.Errorf("%s fixed code: %d", path, code)
		}
	}
	// Wrong codes count as attempts: the fifth locks the code out.
	s.call(t, "POST", "/auth/send-code", "", "", map[string]string{"email": "review@lab.test"}, nil)
	for range 5 {
		s.call(t, "POST", "/auth/verify-code", "", "", map[string]string{"email": "review@lab.test", "code": "111111"}, nil)
	}
	if code := s.call(t, "POST", "/auth/verify-code", "", "", map[string]string{"email": "review@lab.test", "code": "024680"}, nil); code != 401 {
		t.Errorf("after five wrong codes: %d", code)
	}
	// Anyone else gets an emailed code, and the fixed one does not work for them.
	s.call(t, "POST", "/auth/send-code", "", "", map[string]string{"email": "other@lab.test"}, nil)
	if s.Mail.code("other@lab.test") == "" {
		t.Error("no email for another address")
	}
	if s.Mail.code("other@lab.test") != "024680" {
		if code := s.call(t, "POST", "/auth/verify-code", "", "", map[string]string{"email": "other@lab.test", "code": "024680"}, nil); code != 401 {
			t.Errorf("fixed code for another address: %d", code)
		}
	}
	s.signIn(t, "other@lab.test")
}

func TestReviewLoginOff(t *testing.T) {
	s := newServer(t)
	s.H.ReviewEmail = "review@lab.test" // half set: off
	s.signIn(t, "review@lab.test")
	if s.Mail.code("review@lab.test") == "" {
		t.Error("no email")
	}
}
