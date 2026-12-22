package host

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
)

// DiagnoseCmd implements koto diagnose [--json] [--bucket s3://b/p].
// It is doctor plus, when a bucket is given, a conditional-write
// probe (the celld lesson): fleet safety needs a bucket that
// REJECTS stale writes, and some S3 clones accept-and-ignore the
// condition. The probe creates one throwaway key, then proves
// create-if-absent and compare-and-swap both reject, then cleans
// up. No bucket = host checks only, same as doctor.
func DiagnoseCmd(rest []string) error {
	var asJSON bool
	var output, bucket string
	fs := cli.NewFlags()
	fs.Bool("json", &asJSON)
	fs.Str("o,output", &output)
	fs.Str("bucket", &bucket)
	args, err := fs.Parse(rest, cli.UsageByCmd["diagnose"])
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, "diagnose takes no arguments (use --bucket s3://bucket/prefix)")
	}
	if output == "json" {
		asJSON = true
	} else if output != "" && output != "table" {
		return errs.Fail(errs.ExitUsage, "invalid -o/--output %q (want table or json)", output)
	}
	checks, failed := collectDoctorChecks()
	if bucket != "" {
		probeChecks, probeFailed := probeBucket(bucket, s3ClientFromEnv())
		checks = append(checks, probeChecks...)
		failed = failed || probeFailed
	}
	return renderChecks(checks, failed, asJSON)
}

// s3Client is the smallest SigV4 S3 client that can probe
// conditional writes. Endpoint/region/credentials from the usual
// AWS env vars; KOTO_S3_ENDPOINT overrides for S3-compatible stores.
type s3Client struct {
	endpoint  string // https://s3.<region>.amazonaws.com or custom
	region    string
	accessKey string
	secretKey string
	http      *http.Client
}

func s3ClientFromEnv() *s3Client {
	region := os.Getenv("AWS_REGION")
	if region == "" {
		region = os.Getenv("AWS_DEFAULT_REGION")
	}
	if region == "" {
		region = "us-east-1"
	}
	endpoint := os.Getenv("KOTO_S3_ENDPOINT")
	if endpoint == "" {
		endpoint = os.Getenv("AWS_ENDPOINT_URL")
	}
	if endpoint == "" {
		endpoint = "https://s3." + region + ".amazonaws.com"
	}
	return &s3Client{
		endpoint:  strings.TrimRight(endpoint, "/"),
		region:    region,
		accessKey: os.Getenv("AWS_ACCESS_KEY_ID"),
		secretKey: os.Getenv("AWS_SECRET_ACCESS_KEY"),
		http:      &http.Client{Timeout: 30 * time.Second},
	}
}

// put writes body to bucket/key with extra headers; returns status
// and ETag. Signed when credentials are present.
func (c *s3Client) put(bucket, key, body string, headers map[string]string) (int, string, error) {
	return c.do(http.MethodPut, bucket, key, body, headers)
}

func (c *s3Client) do(method, bucket, key, body string, headers map[string]string) (int, string, error) {
	u := c.endpoint + "/" + bucket + "/" + escapeKey(key)
	req, err := http.NewRequest(method, u, strings.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	c.sign(req, body)
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, strings.Trim(resp.Header.Get("ETag"), `"`), nil
}

func escapeKey(key string) string {
	parts := strings.Split(key, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

// sign adds AWS Signature Version 4 headers. No credentials = no
// signing (public/anonymous probe will fail at create, loudly).
func (c *s3Client) sign(req *http.Request, body string) {
	if c.accessKey == "" || c.secretKey == "" {
		return
	}
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	date := now.Format("20060102")
	payloadHash := sha256Hex(body)
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	if tok := os.Getenv("AWS_SESSION_TOKEN"); tok != "" {
		req.Header.Set("X-Amz-Security-Token", tok)
	}
	signedHeaders := []string{"host", "x-amz-content-sha256", "x-amz-date"}
	var canonHeaders strings.Builder
	for _, h := range signedHeaders {
		v := req.Host
		if h != "host" {
			v = req.Header.Get(h)
		}
		canonHeaders.WriteString(h + ":" + strings.TrimSpace(v) + "\n")
	}
	canonical := strings.Join([]string{
		req.Method, req.URL.EscapedPath(), "", canonHeaders.String(),
		strings.Join(signedHeaders, ";"), payloadHash,
	}, "\n")
	scope := date + "/" + c.region + "/s3/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + sha256Hex(canonical)
	key := hmacSHA256([]byte("AWS4"+c.secretKey), date)
	key = hmacSHA256(key, c.region)
	key = hmacSHA256(key, "s3")
	key = hmacSHA256(key, "aws4_request")
	sig := hex.EncodeToString(hmacSHA256(key, toSign))
	req.Header.Set("Authorization", fmt.Sprintf(
		"AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		c.accessKey, scope, strings.Join(signedHeaders, ";"), sig))
}

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

// probeBucket runs create / reject-create / CAS / reject-stale
// against one throwaway key. The two rejects MUST fail (412);
// a store that accepts them is unsafe for fleet ownership.
func probeBucket(bucketURI string, c *s3Client) ([]doctorCheck, bool) {
	var checks []doctorCheck
	failed := false
	record := func(ok bool, name, detail string) {
		status := "ok"
		if !ok {
			status = "fail"
			failed = true
		}
		checks = append(checks, doctorCheck{name, status, detail})
	}
	bucket, prefix, err := parseBucketURI(bucketURI)
	if err != nil {
		record(false, "bucket probe", err.Error())
		return checks, true
	}
	key := strings.Trim(prefix, "/")
	if key != "" {
		key += "/"
	}
	key += fmt.Sprintf(".koto-diagnose-probe-%d", time.Now().UnixNano())
	defer func() { _, _, _ = c.do(http.MethodDelete, bucket, key, "", nil) }()

	// 1. Create-if-absent must succeed.
	status, etag, err := c.put(bucket, key, "koto-probe-1", map[string]string{"If-None-Match": "*"})
	if err != nil || status >= 300 {
		record(false, "bucket conditional create", fmt.Sprintf("— PUT If-None-Match:* -> %d %v (check bucket, endpoint, AWS credentials)", status, err))
		return checks, true
	}
	record(true, "bucket conditional create", "— PUT If-None-Match:* accepted")
	// 2. Create-if-absent again must be rejected.
	status, _, err = c.put(bucket, key, "koto-probe-2", map[string]string{"If-None-Match": "*"})
	record(err == nil && status == http.StatusPreconditionFailed,
		"bucket rejects duplicate create",
		fmt.Sprintf("— second PUT If-None-Match:* -> %d (want 412; a 2xx means this store ignores conditions: UNSAFE for fleet ownership)", status))
	// 3. CAS with the current ETag must succeed (when ETag given).
	if etag != "" {
		status, _, err = c.put(bucket, key, "koto-probe-3", map[string]string{"If-Match": `"` + etag + `"`})
		record(err == nil && status < 300, "bucket compare-and-swap",
			fmt.Sprintf("— PUT If-Match:<etag> -> %d (want 2xx)", status))
	}
	// 4. CAS with a stale ETag must be rejected.
	status, _, err = c.put(bucket, key, "koto-probe-4", map[string]string{"If-Match": `"koto-stale-etag"`})
	record(err == nil && status == http.StatusPreconditionFailed,
		"bucket rejects stale CAS",
		fmt.Sprintf("— PUT If-Match:<stale> -> %d (want 412; a 2xx means split-brain is possible: UNSAFE)", status))
	return checks, failed
}

func parseBucketURI(uri string) (bucket, prefix string, err error) {
	if !strings.HasPrefix(uri, "s3://") {
		return "", "", fmt.Errorf("bucket %q: want s3://bucket[/prefix]", uri)
	}
	rest := strings.TrimPrefix(uri, "s3://")
	bucket, prefix, _ = strings.Cut(rest, "/")
	if bucket == "" {
		return "", "", fmt.Errorf("bucket %q: empty bucket name", uri)
	}
	return bucket, prefix, nil
}
