package saas

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestLanguageSurvivesLoginRetry(t *testing.T) {
	h := New(Config{Users: map[string]string{"alice": t.Name()}}).Handler()
	next := "/link?lang=en&user_code=BCDF-GHJK&jkt=example"
	request := func(path string, form url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		if form != nil {
			r = httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		r.Header.Set("Accept-Language", "zh-CN")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	loc, err := request(next, nil, nil).Result().Location()
	if err != nil || loc.Path != "/login" || loc.Query().Get("lang") != "en" || loc.Query().Get("next") != next {
		t.Fatal("missing login language or return URL")
	}
	form := url.Values{"user": {"alice"}, "password": {""}, "next": {next}}
	for _, w := range []*httptest.ResponseRecorder{request(loc.RequestURI(), nil, nil), request("/login?lang=en", form, nil)} {
		body := html.UnescapeString(w.Body.String())
		for _, want := range []string{`action="/login?lang=en"`, `name="next" value="` + next + `"`, "Sign in to Mock SaaS"} {
			if !strings.Contains(body, want) {
				t.Fatalf("login status %d: missing %q", w.Code, want)
			}
		}
	}
	form.Set("password", t.Name())
	login := request("/login?lang=en", form, nil).Result()
	if login.StatusCode != 303 || login.Header.Get("Location") != next || len(login.Cookies()) != 1 {
		t.Fatal("lost pairing context")
	}
	sid := login.Cookies()[0]
	for path, wants := range map[string][]string{
		next:        {"Device authorization", `value="BCDF-GHJK"`, `value="example"`, `action="/link?lang=en"`, `href="/?lang=en"`},
		"/?lang=en": {"Clear chat", `href="/link?lang=en"`, `action="/logout?lang=en"`},
	} {
		body := request(path, nil, sid).Body.String()
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Fatalf("missing %q", want)
			}
		}
	}
	if got := request("/logout?lang=en", url.Values{}, sid).Header().Get("Location"); got != "/login?lang=en" {
		t.Fatalf("logout: %s", got)
	}
}

func TestLanguageOverrideAllowlist(t *testing.T) {
	h := New(Config{}).Handler()
	for _, tc := range []struct{ query, header, want string }{
		{"zh", "en-US", "登录 Mock SaaS"},
		{"en", "zh-CN", "Sign in to Mock SaaS"},
		{"%3Cscript%3E", "zh", "登录 Mock SaaS"},
		{"de", "de", "Sign in to Mock SaaS"},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/login?lang="+tc.query, nil)
		r.Header.Set("Accept-Language", tc.header)
		h.ServeHTTP(w, r)
		if !strings.Contains(w.Body.String(), tc.want) || strings.Contains(w.Body.String(), "<script>") {
			t.Errorf("invalid login HTML for %s", tc.query)
		}
	}
	for key, pair := range phrases {
		if pair.zh == "" || pair.en == "" {
			t.Errorf("incomplete phrase: %s", key)
		}
	}
}
