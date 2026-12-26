package blob

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

type creds struct {
	Key, Secret, Session string
	expires              time.Time
}

// credError is a login problem: trying the request again will not help.
type credError string

func (e credError) Error() string { return string(e) }

// credSource finds the bucket's keys the way the AWS tools do inside a
// container: AWS_* variables, then the pod's web identity, then the task's or
// pod's credential address. Role keys are renewed before they run out.
type credSource struct {
	mu   sync.Mutex
	have creds
	http *http.Client
	sts  string // test hook; "" = AWS
}

func newCredSource() *credSource {
	return &credSource{http: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (c *credSource) reset() { c.mu.Lock(); c.have = creds{}; c.mu.Unlock() }

func (c *credSource) get(ctx context.Context) (creds, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.have.Key != "" && (c.have.expires.IsZero() || time.Until(c.have.expires) > 5*time.Minute) {
		return c.have, nil
	}
	got, err := c.find(ctx)
	if err != nil {
		if c.have.Key != "" && time.Now().Before(c.have.expires) {
			return c.have, nil // still good for a few minutes
		}
		return creds{}, err
	}
	c.have = got
	return got, nil
}

func (c *credSource) find(ctx context.Context) (creds, error) {
	if k, s := os.Getenv("AWS_ACCESS_KEY_ID"), os.Getenv("AWS_SECRET_ACCESS_KEY"); k != "" && s != "" {
		return creds{Key: k, Secret: s, Session: os.Getenv("AWS_SESSION_TOKEN")}, nil
	}
	if f, role := os.Getenv("AWS_WEB_IDENTITY_TOKEN_FILE"), os.Getenv("AWS_ROLE_ARN"); f != "" && role != "" {
		return c.webIdentity(ctx, f, role)
	}
	if u := os.Getenv("AWS_CONTAINER_CREDENTIALS_FULL_URI"); u != "" {
		return c.container(ctx, u)
	}
	if p := os.Getenv("AWS_CONTAINER_CREDENTIALS_RELATIVE_URI"); p != "" {
		return c.container(ctx, "http://169.254.170.2"+p)
	}
	return creds{}, credError("no keys for the bucket: set AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY, or give the container a role")
}

func (c *credSource) fetch(req *http.Request) ([]byte, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, credError("the container's role did not answer")
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil || resp.StatusCode != 200 {
		return nil, credError("the container's role was refused (" + resp.Status + ")")
	}
	return data, nil
}

func (c *credSource) webIdentity(ctx context.Context, file, role string) (creds, error) {
	tok, err := os.ReadFile(file)
	if err != nil {
		return creds{}, credError("AWS_WEB_IDENTITY_TOKEN_FILE cannot be read")
	}
	at := c.sts
	if at == "" {
		at = "https://sts.amazonaws.com/"
		if r := firstEnv("AWS_REGION", "AWS_DEFAULT_REGION"); r != "" {
			at = "https://sts." + r + ".amazonaws.com/"
		}
	}
	form := url.Values{"Action": {"AssumeRoleWithWebIdentity"}, "Version": {"2011-06-15"}, "RoleArn": {role},
		"RoleSessionName": {"ctx-optimize"}, "WebIdentityToken": {strings.TrimSpace(string(tok))}}
	req, err := http.NewRequestWithContext(ctx, "POST", at, strings.NewReader(form.Encode()))
	if err != nil {
		return creds{}, credError("AWS_REGION is not valid")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	data, err := c.fetch(req)
	if err != nil {
		return creds{}, err
	}
	var r struct {
		C struct {
			AccessKeyId, SecretAccessKey, SessionToken string
			Expiration                                 time.Time
		} `xml:"AssumeRoleWithWebIdentityResult>Credentials"`
	}
	if xml.Unmarshal(data, &r) != nil || r.C.AccessKeyId == "" {
		return creds{}, credError("the container's role gave no keys")
	}
	return creds{r.C.AccessKeyId, r.C.SecretAccessKey, r.C.SessionToken, r.C.Expiration}, nil
}

func (c *credSource) container(ctx context.Context, at string) (creds, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", at, nil)
	if err != nil {
		return creds{}, credError("the container credential address is not valid")
	}
	auth := os.Getenv("AWS_CONTAINER_AUTHORIZATION_TOKEN")
	if f := os.Getenv("AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE"); f != "" {
		b, err := os.ReadFile(f)
		if err != nil {
			return creds{}, credError("AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE cannot be read")
		}
		auth = strings.TrimSpace(string(b))
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	data, err := c.fetch(req)
	if err != nil {
		return creds{}, err
	}
	var r struct {
		AccessKeyId, SecretAccessKey, Token string
		Expiration                          time.Time
	}
	if json.Unmarshal(data, &r) != nil || r.AccessKeyId == "" {
		return creds{}, credError("the container's role gave no keys")
	}
	return creds{r.AccessKeyId, r.SecretAccessKey, r.Token, r.Expiration}, nil
}
