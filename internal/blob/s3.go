package blob

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
)

// The standard library only: an SDK costs start-up time in every command
// (ADR 2026-07-17-bundled-adapter-templates).
type s3 struct {
	base   *url.URL // scheme and host requests go to
	path   string   // "/bucket" with a custom endpoint, else ""
	bucket string
	prefix string // "" or "folder/"
	region string
	http   *http.Client
	creds  *credSource
}

var bucketRe = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

func openS3(addr string) (Store, error) {
	bucket, prefix, _ := strings.Cut(strings.TrimPrefix(addr, "s3://"), "/")
	if !bucketRe.MatchString(bucket) || strings.ContainsAny(prefix, "?#") {
		// The address is not echoed: someone may have put keys in it.
		return nil, errors.New("the bucket address must look like s3://bucket/folder; keys come from AWS_* variables, never from the address")
	}
	if prefix = strings.Trim(prefix, "/"); prefix != "" {
		if err := validKey(prefix); err != nil {
			return nil, err
		}
		prefix += "/"
	}
	s := &s3{bucket: bucket, prefix: prefix, region: firstEnv("AWS_REGION", "AWS_DEFAULT_REGION")}
	if s.region == "" {
		s.region = "us-east-1"
	}
	if ep := firstEnv("AWS_ENDPOINT_URL_S3", "AWS_ENDPOINT_URL"); ep != "" {
		u, err := url.Parse(ep)
		if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" || u.User != nil || strings.Trim(u.Path, "/") != "" {
			return nil, errors.New("AWS_ENDPOINT_URL must look like https://host[:port]")
		}
		s.base, s.path = &url.URL{Scheme: u.Scheme, Host: u.Host}, "/"+bucket
	} else if host := "s3." + s.region + ".amazonaws.com"; strings.Contains(bucket, ".") {
		s.base, s.path = &url.URL{Scheme: "https", Host: host}, "/"+bucket // a dot breaks the certificate name
	} else {
		s.base = &url.URL{Scheme: "https", Host: bucket + "." + host}
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 60 * time.Second
	tr.MaxIdleConnsPerHost = 8
	s.http = &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	s.creds = newCredSource()
	return s, nil
}

func firstEnv(names ...string) string {
	for _, n := range names {
		if v := os.Getenv(n); v != "" {
			return v
		}
	}
	return ""
}

func (s *s3) String() string { return "s3://" + strings.TrimSuffix(s.bucket+"/"+s.prefix, "/") }

type s3Error struct {
	Code string `xml:"Code"`
}

// do sends one signed request and turns any non-2xx into an error that names
// the operation and the service's code, nothing else.
func (s *s3) do(ctx context.Context, method, key string, query url.Values, hdr map[string]string, body io.ReadSeeker) (*http.Response, error) {
	what := method + " " + key
	var last error
	for try := 0; try < 4; try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
				return nil, fmt.Errorf("%s: %s: %w", s, what, ctx.Err())
			case <-time.After(time.Duration(200<<try) * time.Millisecond):
			}
		}
		resp, err := s.once(ctx, method, key, query, hdr, body)
		if err != nil {
			var ce credError
			if errors.As(err, &ce) || ctx.Err() != nil {
				return nil, fmt.Errorf("%s: %w", s, err)
			}
			last = fmt.Errorf("%s: %s: no answer from %s", s, what, s.base.Host)
			if hdr["if-match"] != "" || hdr["if-none-match"] != "" {
				return nil, last // it may have been applied: repeating would report a false conflict
			}
			continue
		}
		if resp.StatusCode/100 == 2 {
			return resp, nil
		}
		var e s3Error
		xml.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e)
		resp.Body.Close()
		conditional := hdr["if-match"] != "" || hdr["if-none-match"] != ""
		switch {
		case e.Code == "NoSuchBucket":
			return nil, fmt.Errorf("%s: there is no such bucket", s)
		case resp.StatusCode == 412, conditional && (resp.StatusCode == 409 || resp.StatusCode == 404):
			return nil, ErrChanged
		case resp.StatusCode == 404:
			return nil, ErrNotFound
		case resp.StatusCode/100 == 3:
			return nil, fmt.Errorf("%s: the bucket is not in region %s; set AWS_REGION", s, s.region)
		}
		if e.Code == "" {
			e.Code = resp.Status
		}
		last = fmt.Errorf("%s: %s: %.80s", s, what, e.Code)
		if e.Code == "ExpiredToken" {
			s.creds.reset()
		} else if resp.StatusCode < 500 && resp.StatusCode != 429 || conditional {
			return nil, last
		}
	}
	return nil, last
}

func (s *s3) once(ctx context.Context, method, key string, query url.Values, hdr map[string]string, body io.ReadSeeker) (*http.Response, error) {
	c, err := s.creds.get(ctx)
	if err != nil {
		return nil, err
	}
	sum, size := hex.EncodeToString(sha256.New().Sum(nil)), int64(0)
	var rd io.Reader
	if body != nil {
		if _, err := body.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		h := sha256.New()
		if size, err = io.Copy(h, body); err != nil {
			return nil, err
		}
		if _, err := body.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		sum, rd = hex.EncodeToString(h.Sum(nil)), io.NopCloser(body) // the transport must not close it: a retry reads it again
		if size == 0 {
			rd = http.NoBody
		}
	}
	p := s.path + "/"
	if key != "" {
		p += s.prefix + key
	}
	uri, q := encode(p, false), canonicalQuery(query)
	raw := s.base.Scheme + "://" + s.base.Host + uri
	if q != "" {
		raw += "?" + q
	}
	req, err := http.NewRequestWithContext(ctx, method, raw, rd)
	if err != nil {
		return nil, errors.New("bad request address")
	}
	req.ContentLength = size
	signed := map[string]string{"host": s.base.Host, "x-amz-content-sha256": sum, "x-amz-date": time.Now().UTC().Format("20060102T150405Z")}
	for k, v := range hdr {
		signed[k] = v
	}
	if c.Session != "" {
		signed["x-amz-security-token"] = c.Session
	}
	for k, v := range signed {
		if k != "host" {
			req.Header.Set(k, v)
		}
	}
	req.Header.Set("Authorization", sign(method, uri, q, signed, sum, s.region, c))
	return s.http.Do(req)
}

func sign(method, uri, query string, hdr map[string]string, sum, region string, c creds) string {
	names := make([]string, 0, len(hdr))
	for k := range hdr {
		names = append(names, k)
	}
	sort.Strings(names)
	var h strings.Builder
	for _, k := range names {
		h.WriteString(k + ":" + strings.TrimSpace(hdr[k]) + "\n")
	}
	list, date := strings.Join(names, ";"), hdr["x-amz-date"]
	req := sha256.Sum256([]byte(strings.Join([]string{method, uri, query, h.String(), list, sum}, "\n")))
	scope := date[:8] + "/" + region + "/s3/aws4_request"
	key := []byte("AWS4" + c.Secret)
	for _, part := range []string{date[:8], region, "s3", "aws4_request", "AWS4-HMAC-SHA256\n" + date + "\n" + scope + "\n" + hex.EncodeToString(req[:])} {
		m := hmac.New(sha256.New, key)
		m.Write([]byte(part))
		key = m.Sum(nil)
	}
	return "AWS4-HMAC-SHA256 Credential=" + c.Key + "/" + scope + ", SignedHeaders=" + list + ", Signature=" + hex.EncodeToString(key)
}

func canonicalQuery(v url.Values) string {
	var out []string
	for k, vs := range v {
		for _, x := range vs {
			out = append(out, encode(k, true)+"="+encode(x, true))
		}
	}
	sort.Strings(out)
	return strings.Join(out, "&")
}

// encode is the encoding the signature is defined over; net/url's differs.
func encode(s string, slash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.IndexByte("-_.~", c) >= 0 || c == '/' && !slash {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func (s *s3) Get(ctx context.Context, key string) (io.ReadCloser, string, error) {
	if err := validKey(key); err != nil {
		return nil, "", err
	}
	resp, err := s.do(ctx, "GET", key, nil, nil, nil)
	if err != nil {
		return nil, "", err
	}
	return resp.Body, resp.Header.Get("ETag"), nil
}

func (s *s3) Put(ctx context.Context, key string, body io.ReadSeeker, cond Cond) (string, error) {
	if err := validKey(key); err != nil {
		return "", err
	}
	hdr := map[string]string{}
	if cond.IfTag != "" {
		hdr["if-match"] = cond.IfTag
	} else if cond.IfAbsent {
		hdr["if-none-match"] = "*"
	}
	resp, err := s.do(ctx, "PUT", key, nil, hdr, body)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	return resp.Header.Get("ETag"), nil
}

func (s *s3) Delete(ctx context.Context, key string) error {
	if err := validKey(key); err != nil {
		return err
	}
	resp, err := s.do(ctx, "DELETE", key, nil, nil, nil)
	if errors.Is(err, ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	return resp.Body.Close()
}

func (s *s3) List(ctx context.Context, prefix string) ([]Object, error) {
	var out []Object
	for token := ""; ; {
		q := url.Values{"list-type": {"2"}, "prefix": {s.prefix + prefix}}
		if token != "" {
			q.Set("continuation-token", token)
		}
		resp, err := s.do(ctx, "GET", "", q, nil, nil)
		if err != nil {
			return nil, err
		}
		var r struct {
			Contents []struct {
				Key          string
				Size         int64
				LastModified time.Time
			}
			NextContinuationToken string
		}
		err = xml.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&r)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: the list of objects was not readable", s)
		}
		for _, c := range r.Contents {
			out = append(out, Object{strings.TrimPrefix(c.Key, s.prefix), c.Size, c.LastModified})
		}
		if token = r.NextContinuationToken; token == "" {
			return out, nil
		}
	}
}
