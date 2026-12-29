// SPDX-License-Identifier: BSD-3-Clause

package nodeapi_test

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"testing"
	"time"

	"github.com/sineferro/parliament/internal/realnode"
	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/nodeapi/nodetest"
)

// dial starts a real node and is its client.
func dial(t *testing.T, platform ...string) *nodeapi.Client {
	t.Helper()
	admin, _ := realnode.Serve(t, nil, platform...)
	c, err := nodeapi.Dial(admin, realnode.Token)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A real node is held to what the stand-in of the other tests is.
func TestBehaves(t *testing.T) {
	nodetest.Behaves(t, func(t *testing.T) nodetest.Rig {
		c := dial(t, "riser")
		return nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a", Link: "card1", Other: "card2"}
	})
}

func TestInput(t *testing.T) {
	tyto, roost := realnode.Need(t)
	t.Setenv(realnode.Roost, nodetest.InputRoost(t, tyto, roost))
	c := dial(t, "levels", "--bundle", "b1")
	nodetest.TakesInput(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a"}, nodetest.Input)
}

func TestAReaderIsToldLess(t *testing.T) {
	const token = "a-token-that-may-only-read"
	admin, _ := realnode.Serve(t, []string{"TYTO_ADMIN_READ_TOKEN=" + token}, "levels", "--bundle", "b1")
	c, err := nodeapi.Dial(admin, realnode.Token)
	if err != nil {
		t.Fatal(err)
	}
	c.Reader = func(context.Context) string { return token }
	nodetest.TellsAReaderLess(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a"})
	if clocks, err := c.ControllerClocksAsReader(t.Context()); err != nil || len(clocks) == 0 {
		t.Errorf("a reader gets the clocks %v, %v", clocks, err)
	}
	c.Reader = func(context.Context) string { return "another-token-than-that" }
	if _, err := c.ReadAsReader(t.Context(), "status", ""); err != nodeapi.ErrToken {
		t.Errorf("with another token it is %v", err)
	}
}

func TestChoice(t *testing.T) {
	tyto, roost := realnode.Need(t)
	t.Setenv(realnode.Roost, nodetest.ChoiceRoost(t, tyto, roost))
	c := dial(t, "levels", "--bundle", "b1")
	nodetest.TakesChoice(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a"}, nodetest.Choice)
}

func TestReplacement(t *testing.T) {
	c := dial(t, nodetest.CardPlatform, "--bundle", "b1")
	nodetest.TakesReplacement(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a"}, nodetest.Card, nodetest.CardPort)
}

func TestNumbers(t *testing.T) {
	_, roost := realnode.Need(t)
	t.Setenv(realnode.Roost, nodetest.CardRoost(t, roost))
	c := dial(t, nodetest.CardPlatform, "--bundle", "b1")
	nodetest.TakesNumbers(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a"}, nodetest.Card, nodetest.CardPort,
		nodetest.CardAt)
}

func TestAGUIDFollowsItsAddress(t *testing.T) {
	c := dial(t, nodetest.CardPlatform, "--bundle", "b1")
	nodetest.GUIDFollows(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a"}, nodetest.Card, nodetest.CardPort)
}

func TestCable(t *testing.T) {
	c := dial(t, nodetest.CablePlatform, "--bundle", "b1")
	nodetest.TakesCable(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a"}, nodetest.CablePort)
}

func TestPart(t *testing.T) {
	c := dial(t, "riser")
	nodetest.TakesPart(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a", Link: "card1"})
}

func TestBMC(t *testing.T) {
	c := dial(t, "levels", "--bundle", "b1")
	nodetest.TakesBMC(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a"})
}

func TestCondition(t *testing.T) {
	realnode.Need(t)
	t.Setenv(realnode.Roost, "../examples/rack/roost")
	c := dial(t, nodetest.DetectorPlatform)
	nodetest.TakesCondition(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed"}, nodetest.Detector)
}

func TestLevel(t *testing.T) {
	c := dial(t, "levels", "--bundle", "b1")
	nodetest.MovesLevel(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a"}, "b2")
}

func TestRestoreBehindARequest(t *testing.T) {
	_, roost := realnode.Need(t)
	t.Setenv(realnode.Roost, nodetest.SlowRoost(t, roost))
	admin, redfish := realnode.Serve(t, nil, nodetest.SlowPlatform)
	c, err := nodeapi.Dial(admin, realnode.Token)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} //nolint:gosec // a node signs its own
	defer transport.CloseIdleConnections()
	get := func(path string, sent func()) error {
		ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{
			WroteRequest: func(httptrace.WroteRequestInfo) { sent() }})
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+redfish+path, nil)
		if err != nil {
			return err
		}
		req.SetBasicAuth("admin", "0123456789abcdef")
		resp, err := transport.RoundTrip(req)
		if err != nil {
			return err
		}
		_, err = io.Copy(io.Discard, resp.Body)
		return errors.Join(err, resp.Body.Close())
	}
	slow := make(chan error, 1)
	occupy := func(time.Duration) {
		sent := make(chan struct{})
		// On a connection that is there already, or its handshake would come between.
		if err := get("/redfish/v1", func() {}); err != nil {
			t.Fatal(err)
		}
		go func() { slow <- get("/redfish/v1/Systems?$select=Id", func() { close(sent) }) }()
		<-sent
		// Nothing says that the node has read it, but it answers this one, which came later and by a new connection.
		if err := get("/redfish/v1", func() {}); err != nil {
			t.Fatal(err)
		}
	}
	nodetest.RestoresBehindARequest(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a", Link: "card1"}, occupy)
	if err := <-slow; err != nil {
		t.Errorf("the request that it waited for: %v", err)
	}
}

func TestFeeds(t *testing.T) {
	realnode.Need(t)
	t.Setenv(realnode.Roost, "../examples/rack/roost")
	c := dial(t, nodetest.FeedPlatform)
	nodetest.TakesFeeds(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a"}, nodetest.FeedSupplies)
}
