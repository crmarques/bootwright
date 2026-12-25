package kube

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	maxAnswer = 256 << 20
	patience  = time.Minute // for one answer: a webhook can take half of it
)

// Error is an answer that refuses, or no answer.
type Error struct {
	Status  int    // of the answer; 0 when there was none
	Reason  string // the word of the API, for example `NotFound`, or `NotYet`. An answer of somebody else has none.
	Message string
	Again   bool // it can go away by itself
}

func (e *Error) Error() string { return e.Message }

// NotYet is an error that Retry waits for. An empty text gives no error.
func NotYet(found string) error {
	if found == "" {
		return nil
	}
	return &Error{Reason: "NotYet", Message: found, Again: true}
}

// Retry calls try until it gives no error, or one that waiting does not heal. When ctx ends before, it gives the last
// error that it waited for.
func Retry(ctx context.Context, try func() error) error {
	var last error
	for pause := 50 * time.Millisecond; ; pause = min(2*pause, 5*time.Second) {
		err := try()
		var answer *Error
		if errors.As(err, &answer) && answer.Again {
			last = err
		} else if ctx.Err() == nil || err == nil || last == nil {
			return err
		}
		select {
		case <-ctx.Done():
			return last
		case <-time.After(pause):
		}
	}
}

// ask sends one request and gives the object in the answer.
func (c *Cluster) ask(ctx context.Context, method, path string, body Object) (Object, error) {
	var data []byte
	if body != nil {
		var err error
		if data, err = json.Marshal(body); err != nil {
			return nil, fmt.Errorf("an object for %s cannot be written as JSON: %w", path, err)
		}
	}
	short, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	request, err := http.NewRequestWithContext(short, method, c.server+path, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/json")
	if method == http.MethodPatch {
		request.Header.Set("Content-Type", "application/apply-patch+yaml")
	}
	if c.token != "" {
		request.Header.Set("Authorization", "Bearer "+c.token)
	}
	response, err := c.http.Do(request)
	if err == nil {
		defer response.Body.Close()
		data, err = io.ReadAll(io.LimitReader(response.Body, maxAnswer))
	}
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	if err != nil {
		_, noTrust := errors.AsType[*tls.CertificateVerificationError](err)
		return nil, &Error{Message: "the API of the cluster does not answer: " + err.Error(), Again: !noTrust}
	}
	var answer Object
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	err = decoder.Decode(&answer)
	if status := response.StatusCode; status >= 300 {
		refusal := &Error{Status: status, Again: status == http.StatusTooManyRequests || status >= 500}
		if err == nil && answer["kind"] == "Status" {
			refusal.Reason, _ = answer["reason"].(string)
			refusal.Message, _ = answer["message"].(string)
			// For an object that the schema of its kind does not allow, the API says 500 without a reason. Only another
			// object helps.
			if refusal.Reason == "" && strings.HasPrefix(refusal.Message, "failed to create typed patch object") {
				refusal.Reason, refusal.Again = "Invalid", false
			}
		}
		if refusal.Message == "" {
			text := strings.Join(strings.Fields(string(data)), " ")
			refusal.Message = fmt.Sprintf("the API of the cluster answers %s for %s: %s", response.Status, path, text[:min(len(text), 200)])
		}
		return nil, refusal
	}
	if err != nil || answer == nil {
		return nil, &Error{Message: "the API of the cluster gave an answer that is no object", Again: true}
	}
	return answer, nil
}

// missing says whether the API proves that an object is not there. A 404 without a reason says only that it does not
// serve the path.
func missing(err error) bool {
	answer, ok := errors.AsType[*Error](err)
	return ok && answer.Status == http.StatusNotFound && answer.Reason == "NotFound"
}
