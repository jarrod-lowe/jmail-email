// Package rawemail gets an email from ses-mail, as SES received it. ses-mail's API gives a link to the one email, and
// the link gives the email. The API's document is in rdk-fetched/raw-email.
//
// Anyone who holds a link can read the email, so no error has it, or anything else that isn't ours.
package rawemail

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
)

// MaxBytes is the biggest email that is fetched. SES takes 40 MB, and adds a few headers.
const MaxBytes = 42 << 20

const (
	tries       = 3
	firstWait   = 500 * time.Millisecond // it doubles
	linkTimeout = 15 * time.Second       // more than ses-mail's function has
	getTimeout  = 45 * time.Second
	maxAnswer   = 64 << 10
)

// These errors stay, however often the email is asked for.
var (
	ErrMissing = errors.New("ses-mail doesn't have the raw email")
	ErrTooBig  = errors.New("the raw email is bigger than any that SES takes")
)

// Client gets emails. It can be used by many goroutines at once.
type Client struct {
	url         string
	region      string
	credentials aws.CredentialsProvider
	http        *http.Client
}

// New makes a client. The address is that of ses-mail's API. The config's credentials sign each request, and its Region
// has to be that of the API.
func New(address string, config aws.Config) (*Client, error) {
	if !safe(address) {
		return nil, errors.New("the address of ses-mail's API is not an https address")
	}
	if config.Region == "" || config.Credentials == nil {
		return nil, errors.New("the AWS config has no Region, or no credentials")
	}
	return &Client{
		url: strings.TrimSuffix(address, "/"), region: config.Region, credentials: config.Credentials,
		http: &http.Client{
			// A redirect could lead anywhere.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// safe says whether an address has https, or is on this computer, as in a test.
func safe(address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return u.Scheme == "https" || u.Scheme == "http" && ip != nil && ip.IsLoopback()
}

// Get gives the email with this SES message ID. It tries three times, over a few seconds. Each try has a new link, as a
// link can stop working before its time.
func (c *Client) Get(ctx context.Context, id string) ([]byte, error) {
	wait := firstWait
	for try := 1; ; try++ {
		raw, err := c.once(ctx, id)
		if err == nil || try == tries || !mayPass(err) {
			return raw, err
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(wait):
			wait *= 2
		}
	}
}

func (c *Client) once(ctx context.Context, id string) ([]byte, error) {
	link, err := c.link(ctx, id)
	if err != nil {
		return nil, err
	}
	return c.download(ctx, link)
}

// refusal is an answer that isn't the one we want.
type refusal struct {
	from   string
	status int
}

func (r *refusal) Error() string { return fmt.Sprintf("%s answered %d", r.from, r.status) }

const linkCall, emailCall = "ses-mail's API", "the link to the raw email"

// mayPass says whether to try again at once. A link that is refused may only be too old.
func mayPass(err error) bool {
	if errors.Is(err, ErrMissing) || errors.Is(err, ErrTooBig) {
		return false
	}
	r, ok := errors.AsType[*refusal](err)
	return !ok || r.from == emailCall || r.status == http.StatusTooManyRequests || r.status >= http.StatusInternalServerError
}

func (c *Client) link(ctx context.Context, id string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, linkTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url+"/v1/emails/"+url.PathEscape(id)+"/link", nil)
	if err != nil {
		return "", errors.New("the request to ses-mail's API can't be made")
	}
	credentials, err := c.credentials.Retrieve(ctx)
	if err != nil {
		return "", errors.New("there are no AWS credentials to sign with")
	}
	empty := sha256.Sum256(nil)
	if err := v4.NewSigner().SignHTTP(ctx, credentials, request, hex.EncodeToString(empty[:]), "execute-api", c.region, time.Now()); err != nil {
		return "", errors.New("the request to ses-mail's API can't be signed")
	}
	status, body, err := c.send(request, linkCall, maxAnswer)
	if err != nil {
		return "", err
	}
	var answer struct {
		URL   string `json:"url"`
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	bad := json.Unmarshal(body, &answer) != nil
	switch {
	case status == http.StatusNotFound && answer.Error.Code == "notFound": // AWS's own 404 says that the path is wrong
		return "", ErrMissing
	case status != http.StatusOK:
		return "", &refusal{linkCall, status}
	case bad || !safe(answer.URL):
		return "", errors.New("ses-mail's API gave no usable link")
	}
	return answer.URL, nil
}

func (c *Client) download(ctx context.Context, link string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, getTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, errors.New("ses-mail's API gave no usable link")
	}
	request.Header.Set("Accept-Encoding", "identity") // or Go would ask for gzip, and unzip what it gets
	status, raw, err := c.send(request, emailCall, MaxBytes)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, &refusal{emailCall, status}
	}
	return raw, nil
}

// send gives the whole answer, if it has at most so many bytes. The error of net/http has the link in it, so it is never
// passed on.
func (c *Client) send(request *http.Request, from string, most int64) (status int, body []byte, err error) {
	lost := errors.New("there was no whole answer from " + from)
	answer, err := c.http.Do(request)
	if err != nil {
		return 0, nil, lost
	}
	defer func() { _ = answer.Body.Close() }()
	if answer.ContentLength > most {
		return 0, nil, ErrTooBig
	}
	var all bytes.Buffer
	// One piece of the right size, as a buffer that grows would need up to three times as much. ReadFrom wants some
	// room left at the end.
	all.Grow(int(max(answer.ContentLength, 0)) + bytes.MinRead)
	if _, err := all.ReadFrom(io.LimitReader(answer.Body, most+1)); err != nil {
		return 0, nil, lost
	}
	if int64(all.Len()) > most {
		return 0, nil, ErrTooBig
	}
	return answer.StatusCode, all.Bytes(), nil
}
