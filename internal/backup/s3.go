package backup

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

// UploadS3 uploads data to an S3-compatible bucket using AWS Signature Version 4 (no external SDK required).
func UploadS3(ctx context.Context, dest BackupDestination, key string, data []byte) error {
	return UploadS3Stream(ctx, dest, key, bytes.NewReader(data), int64(len(data)), sha256Hex(data))
}

// UploadS3File uploads the file at path without loading it into memory: it hashes the file in one
// pass, then streams it as the request body.
func UploadS3File(ctx context.Context, dest BackupDestination, key, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	size, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return UploadS3Stream(ctx, dest, key, f, size, hex.EncodeToString(h.Sum(nil)))
}

// UploadS3Stream PUTs size bytes read from body, whose SHA-256 is payloadHash, to the bucket.
func UploadS3Stream(ctx context.Context, dest BackupDestination, key string, body io.Reader, size int64, payloadHash string) error {
	if strings.TrimSpace(dest.S3Bucket) == "" {
		return errors.New("S3 bucket is required")
	}
	if strings.TrimSpace(dest.S3AccessKey) == "" || strings.TrimSpace(dest.S3SecretKey) == "" {
		return errors.New("S3 access key and secret key are required")
	}
	region := strings.TrimSpace(dest.S3Region)
	if region == "" {
		region = "us-east-1"
	}
	key = strings.TrimLeft(key, "/")
	if prefix := strings.Trim(dest.S3Prefix, "/"); prefix != "" {
		key = prefix + "/" + key
	}

	targetURL, hostHeader, canonicalURI, err := buildS3URL(dest, region, key)
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, targetURL, io.NopCloser(body))
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Host = hostHeader
	req.Header.Set("Content-Type", "application/gzip")
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	req.Header.Set("X-Amz-Date", amzDate)

	headers := map[string]string{
		"host":                 hostHeader,
		"x-amz-content-sha256": payloadHash,
		"x-amz-date":           amzDate,
	}
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var canonicalHeaders strings.Builder
	for _, k := range keys {
		canonicalHeaders.WriteString(k)
		canonicalHeaders.WriteByte(':')
		canonicalHeaders.WriteString(strings.TrimSpace(headers[k]))
		canonicalHeaders.WriteByte('\n')
	}
	signedHeaders := strings.Join(keys, ";")

	canonicalReq := strings.Join([]string{
		http.MethodPut,
		canonicalURI,
		"",
		canonicalHeaders.String(),
		signedHeaders,
		payloadHash,
	}, "\n")

	scope := fmt.Sprintf("%s/%s/s3/aws4_request", dateStamp, region)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		sha256Hex([]byte(canonicalReq)),
	}, "\n")

	sigKey := deriveSigningKey(dest.S3SecretKey, dateStamp, region, "s3")
	signature := hex.EncodeToString(hmacSHA256(sigKey, stringToSign))
	auth := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		dest.S3AccessKey, scope, signedHeaders, signature)
	req.Header.Set("Authorization", auth)

	// No overall client timeout: a large archive can take longer than any fixed limit to upload.
	// The caller's ctx bounds the request instead.
	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("S3 PUT %s: %s %s", targetURL, resp.Status, strings.TrimSpace(string(msg)))
	}
	return nil
}

func buildS3URL(dest BackupDestination, region, key string) (fullURL, hostHeader, canonicalURI string, err error) {
	escapedKey := escapeS3Path(key)
	endpoint := strings.TrimSpace(dest.S3Endpoint)
	if endpoint == "" {
		hostHeader = fmt.Sprintf("%s.s3.%s.amazonaws.com", dest.S3Bucket, region)
		canonicalURI = "/" + escapedKey
		fullURL = "https://" + hostHeader + canonicalURI
		return fullURL, hostHeader, canonicalURI, nil
	}
	if !strings.Contains(endpoint, "://") {
		endpoint = "https://" + endpoint
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return "", "", "", fmt.Errorf("invalid S3 endpoint %q", dest.S3Endpoint)
	}
	basePath := strings.TrimRight(u.EscapedPath(), "/")
	if dest.S3PathStyle || strings.Contains(u.Host, "localhost") || strings.Contains(u.Host, "127.0.0.1") {
		hostHeader = u.Host
		canonicalURI = basePath + "/" + url.PathEscape(dest.S3Bucket) + "/" + escapedKey
	} else {
		hostHeader = dest.S3Bucket + "." + u.Host
		canonicalURI = basePath + "/" + escapedKey
	}
	fullURL = fmt.Sprintf("%s://%s%s", u.Scheme, hostHeader, canonicalURI)
	return fullURL, hostHeader, canonicalURI, nil
}

func escapeS3Path(p string) string {
	parts := strings.Split(p, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(data))
	return mac.Sum(nil)
}

func deriveSigningKey(secret, dateStamp, region, service string) []byte {
	kDate := hmacSHA256([]byte("AWS4"+secret), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, service)
	return hmacSHA256(kService, "aws4_request")
}
