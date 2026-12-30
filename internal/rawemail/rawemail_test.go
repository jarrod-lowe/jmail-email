package rawemail

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
)

const (
	id    = "made-up_Message1"
	email = "Subject: secret\r\n\r\nsecret"
)

// step is how one request is answered. The body can have the server's address in it, as SERVER.
type step struct {
	status int
	body   string
}

const (
	goodLink  = `{"url": "SERVER/bucket/secret?signature=1", "expiresAt": "2026-12-30T02:10:00Z"}`
	notFound  = `{"error": {"code": "notFound", "message": "secret"}}`
	awsAnswer = `{"message": "secret"}`
)

func config() aws.Config {
	return aws.Config{
		Region: "ap-southeast-2",
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: "made-up", SecretAccessKey: "made-up"}, nil
		}),
	}
}

// sesMail answers the requests for links and those for the email with these, one after another. The last is repeated.
type sesMail struct {
	links, emails        []step
	mu                   sync.Mutex
	askedLinks, askedFor int
}

func (s *sesMail) start(t *testing.T) *Client {
	t.Helper()
	var server *httptest.Server
	next := func(w http.ResponseWriter, steps []step, asked *int) {
		s.mu.Lock()
		now := steps[min(*asked, len(steps)-1)]
		*asked++
		s.mu.Unlock()
		if now.status == 0 { // break off in the middle, as Go itself asks again if nothing came
			w.Header().Set("Content-Length", "100")
			_, _ = fmt.Fprint(w, "secret")
			_ = http.NewResponseController(w).Flush()
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(now.status)
		_, _ = fmt.Fprint(w, strings.ReplaceAll(now.body, "SERVER", server.URL))
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/emails/"+id+"/link", func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Authorization"), "/ap-southeast-2/execute-api/aws4_request") {
			t.Error("the request for a link isn't signed")
		}
		next(w, s.links, &s.askedLinks)
	})
	mux.HandleFunc("GET /bucket/secret", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("the link was sent our signature")
		}
		if r.Header.Get("Accept-Encoding") != "identity" {
			t.Error("the email could come zipped")
		}
		next(w, s.emails, &s.askedFor)
	})
	server = httptest.NewServer(mux)
	t.Cleanup(server.Close)
	c, err := New(server.URL+"/", config())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestGet(t *testing.T) {
	link, whole := step{200, goodLink}, step{200, email}
	for name, tc := range map[string]struct {
		links, emails   []step
		want            string // of the error, or empty
		askedL, askedFo int
	}{
		"at once":                      {[]step{link}, []step{whole}, "", 1, 1},
		"API down, then up":            {[]step{{503, awsAnswer}, {0, ""}, link}, []step{whole}, "", 3, 1},
		"busy":                         {[]step{{429, awsAnswer}, link}, []step{whole}, "", 2, 1},
		"a link that is refused":       {[]step{link}, []step{{403, "secret"}, whole}, "", 2, 2},
		"a download that breaks":       {[]step{link}, []step{{0, ""}, whole}, "", 2, 2},
		"missing":                      {[]step{{404, notFound}}, nil, "ses-mail doesn't have the raw email", 1, 0},
		"AWS's own 404":                {[]step{{404, awsAnswer}}, nil, "ses-mail's API answered 404", 1, 0},
		"no permission":                {[]step{{403, awsAnswer}}, nil, "ses-mail's API answered 403", 1, 0},
		"always down":                  {[]step{{500, "secret"}}, nil, "ses-mail's API answered 500", 3, 0},
		"no answer":                    {[]step{{0, ""}}, nil, "there was no whole answer from ses-mail's API", 3, 0},
		"no link in the answer":        {[]step{{200, `{}`}}, nil, "ses-mail's API gave no usable link", 3, 0},
		"not JSON":                     {[]step{{200, `secret`}}, nil, "ses-mail's API gave no usable link", 3, 0},
		"a link without https":         {[]step{{200, `{"url": "http://secret.example/"}`}}, nil, "ses-mail's API gave no usable link", 3, 0},
		"a link that is always bad":    {[]step{link}, []step{{403, "secret"}}, "the link to the raw email answered 403", 3, 3},
		"a redirect":                   {[]step{link}, []step{{302, ""}}, "the link to the raw email answered 302", 3, 3},
		"the email is gone since then": {[]step{link, {404, notFound}}, []step{{404, "secret"}}, "ses-mail doesn't have the raw email", 2, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := &sesMail{links: tc.links, emails: tc.emails}
			got, err := s.start(t).Get(t.Context(), id)
			switch {
			case tc.want == "" && (err != nil || string(got) != email):
				t.Errorf("got %q and the error %v", got, err)
			case tc.want != "" && (err == nil || err.Error() != tc.want):
				t.Errorf("got the error %v, want %s", err, tc.want)
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.askedLinks != tc.askedL || s.askedFor != tc.askedFo {
				t.Errorf("%d links and %d emails were asked for, want %d and %d", s.askedLinks, s.askedFor, tc.askedL, tc.askedFo)
			}
		})
	}
}

func TestTooBig(t *testing.T) {
	for name, length := range map[string]string{"says so": fmt.Sprint(MaxBytes + 1), "doesn't say": ""} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/link") {
				_, _ = fmt.Fprintf(w, `{"url": "http://%s/email"}`, r.Host)
				return
			}
			if length != "" {
				w.Header().Set("Content-Length", length)
			}
			for range (MaxBytes >> 20) + 1 {
				if _, err := w.Write(make([]byte, 1<<20)); err != nil {
					return
				}
			}
		}))
		c, err := New(server.URL, config())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Get(t.Context(), id); !errors.Is(err, ErrTooBig) {
			t.Errorf("%s: got the error %v", name, err)
		}
		server.Close()
	}
}

func TestStopsWithTheContext(t *testing.T) {
	s := &sesMail{links: []step{{503, awsAnswer}}}
	c := s.start(t)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, err := c.Get(ctx, id)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil || s.askedLinks != 1 {
		t.Errorf("got the error %v after %d tries", err, s.askedLinks)
	}
}

func TestNewRefuses(t *testing.T) {
	for _, address := range []string{"", "ses-mail.example", "http://ses-mail.example", "://"} {
		if _, err := New(address, config()); err == nil {
			t.Errorf("%q is taken as an address", address)
		}
	}
	if _, err := New("https://ses-mail.example", aws.Config{}); err == nil {
		t.Error("a config with nothing in it is taken")
	}
}
