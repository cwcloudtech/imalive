package discord

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type answers func(*http.Request) (*http.Response, error)

func (a answers) RoundTrip(r *http.Request) (*http.Response, error) { return a(r) }

// The text of a user can't ping the channel of Slack, and Discord shows it as it is.
func TestTheTextIsEscapedForSlackOnly(t *testing.T) {
	for want, d := range map[string]*Webhook{"&lt;!channel&gt; &amp; co": NewSlack("T/B/c"), "<!channel> & co": NewDiscord("1/a")} {
		var got string
		d.http = &http.Client{Transport: answers(func(r *http.Request) (*http.Response, error) {
			var p struct{ Attachments []struct{ Text string } }
			if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
				return nil, err
			}
			got = p.Attachments[0].Text
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ok"))}, nil
		})}
		if err := d.Send(t.Context(), "", "INFO", "<!channel> & co", ""); err != nil || got != want {
			t.Errorf("got %q (%v), want %q", got, err, want)
		}
	}
}
