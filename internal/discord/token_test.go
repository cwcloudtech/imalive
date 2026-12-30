package discord

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

type unreachable struct{}

func (unreachable) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("no route to host")
}

// The token is in the URL, which the errors of net/http quote.
func TestErrorsHideTheToken(t *testing.T) {
	for _, d := range []*Webhook{NewDiscord("123/secret-token"), NewDiscord("123/secret-token\nx")} {
		d.http = &http.Client{Transport: unreachable{}}
		err := d.Send(context.Background(), "", "", "", "")
		if err == nil {
			t.Fatal("the failure isn't reported")
		}
		if got := err.Error(); strings.Contains(got, "secret-token") {
			t.Errorf("the token leaks: %s", got)
		}
	}
}
