package ai

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"

	"charshare/core/data"
	"charshare/core/jsonx"
)

// Problem is why an AI server can't be used, as far as that can be told.
type Problem string

const (
	Unreachable  Problem = "unreachable"
	Unauthorized Problem = "unauthorized" // the API key is missing or wrong
	NoModel      Problem = "model"        // the server doesn't have it
	WrongAddress Problem = "address"      // something else answers there
	OtherProblem Problem = "other"
)

// CheckError is what Check found.
type CheckError struct {
	Problem Problem
	Err     error // what the server or the system says
}

func (e *CheckError) Error() string { return e.Err.Error() }
func (e *CheckError) Unwrap() error { return e.Err }

// ProblemOf tells what an error of any request to an AI server means.
func ProblemOf(err error) Problem {
	if found, ok := errors.AsType[*CheckError](err); ok {
		return found.Problem
	}
	if _, ok := errors.AsType[*url.Error](err); ok {
		return Unreachable
	}
	if answer, ok := errors.AsType[*StatusError](err); ok {
		return problemOf(answer.Status, answer.Body)
	}
	return problemOf(0, err.Error())
}

const checkTimeout = 2 * time.Minute // as the server may have to load the model

// Check finds out whether a server is there and has the model. Ollama can tell
// without running it; others are asked for a very short reply.
func (a *AI) Check(ctx context.Context, c data.ProviderConfig) error {
	c.MaxTokens = 1
	name, r, err := buildRequest(c, []Message{{"user", "Hi"}})
	if err != nil {
		return err
	}
	if c.Provider == data.Ollama {
		r.URL = strings.TrimSuffix(r.URL, "/chat") + "/show"
		if r.Body, err = jsonx.Marshal(map[string]string{"model": c.Model}); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeoutCause(ctx, checkTimeout, fmt.Errorf("%s didn't answer within %v", name, checkTimeout))
	defer cancel()
	unreachable := func(err error) error {
		if ctx.Err() != nil {
			err = context.Cause(ctx)
		}
		return &CheckError{Unreachable, err}
	}
	response, err := a.Fetch(ctx, r)
	if err != nil {
		return unreachable(err)
	}
	defer response.Body.Close()
	if response.Status < 200 || response.Status > 299 {
		body, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBody))
		answer := &StatusError{name, response.Status, string(bytes.TrimSpace(body))}
		return &CheckError{ProblemOf(answer), answer}
	}
	if c.Provider == data.Ollama {
		body, err := io.ReadAll(response.Body)
		if err != nil {
			return unreachable(err)
		}
		if !bytes.HasPrefix(bytes.TrimSpace(body), []byte("{")) {
			return &CheckError{WrongAddress, fmt.Errorf("%s doesn't answer there", name)}
		}
		return nil
	}
	// Errors can also come as a part of the reply.
	lines := bufio.NewReader(response.Body)
	answered := false
	for {
		line, readErr := lines.ReadBytes('\n')
		if _, err := parseLine(line); err != nil {
			return &CheckError{ProblemOf(err), err}
		}
		answered = answered || bytes.Contains(line, []byte(`"choices"`))
		if readErr == io.EOF && !answered {
			return &CheckError{WrongAddress, fmt.Errorf("no AI server answers at %s", r.URL)}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return unreachable(readErr)
		}
	}
}

// noModel is how servers say that they don't have one. Other errors, such as
// for a chat that is too long, may be about models as well.
var noModel = regexp.MustCompile(`(?is)model.*(not found|not exist)|(no such|unknown|invalid|not a valid) model|no endpoints found`)

func problemOf(status int, message string) Problem {
	switch {
	case status == 401 || status == 403:
		return Unauthorized
	case noModel.MatchString(message):
		return NoModel
	case status == 404 || status == 405:
		return WrongAddress
	}
	return OtherProblem
}
