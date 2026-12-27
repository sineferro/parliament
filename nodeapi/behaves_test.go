// SPDX-License-Identifier: BSD-3-Clause

package nodeapi_test

import (
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"testing"
	"time"

	"github.com/sineferro/roost/clock"

	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/internal/realnode"
	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/nodeapi/nodetest"
)

// A real node is held to what the stand-in of the other tests is.
func TestBehaves(t *testing.T) {
	nodetest.Behaves(t, func(t *testing.T) nodetest.Rig {
		c, err := nodeapi.Dial(nodeapi.ServeNode(t, "riser"), nodeapi.NodeToken)
		if err != nil {
			t.Fatal(err)
		}
		return nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a", Link: "card1", Other: "card2"}
	})
}

func TestInput(t *testing.T) {
	tyto, roost := realnode.Need(t)
	t.Setenv(realnode.Roost, nodetest.InputRoost(t, tyto, roost))
	c, err := nodeapi.Dial(nodeapi.ServeNode(t, "levels", "--bundle", "b1"), nodeapi.NodeToken)
	if err != nil {
		t.Fatal(err)
	}
	nodetest.TakesInput(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a"}, nodetest.Input)
}

func TestChoice(t *testing.T) {
	tyto, roost := realnode.Need(t)
	t.Setenv(realnode.Roost, nodetest.ChoiceRoost(t, tyto, roost))
	c, err := nodeapi.Dial(nodeapi.ServeNode(t, "levels", "--bundle", "b1"), nodeapi.NodeToken)
	if err != nil {
		t.Fatal(err)
	}
	nodetest.TakesChoice(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a"}, nodetest.Choice)
}

func TestReplacement(t *testing.T) {
	c, err := nodeapi.Dial(nodeapi.ServeNode(t, nodetest.CardPlatform, "--bundle", "b1"), nodeapi.NodeToken)
	if err != nil {
		t.Fatal(err)
	}
	nodetest.TakesReplacement(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a"}, nodetest.Card, nodetest.CardPort)
}

// A tyto before v0.14.0, which has a roost before v0.8.0, draws the GUID anew. Nothing in parliament asks for either.
func TestAGUIDFollowsItsAddress(t *testing.T) {
	tyto, _ := realnode.Need(t)
	if has, err := fleet.RoostOf(t.Context(), clock.Real(), tyto); err != nil {
		t.Fatal(err)
	} else if has == "v0.7.0" {
		t.Skip("this tyto draws a GUID whatever MAC address is stated")
	}
	c, err := nodeapi.Dial(nodeapi.ServeNode(t, nodetest.CardPlatform, "--bundle", "b1"), nodeapi.NodeToken)
	if err != nil {
		t.Fatal(err)
	}
	nodetest.GUIDFollows(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a"}, nodetest.Card, nodetest.CardPort)
}

func TestCable(t *testing.T) {
	c, err := nodeapi.Dial(nodeapi.ServeNode(t, nodetest.CablePlatform, "--bundle", "b1"), nodeapi.NodeToken)
	if err != nil {
		t.Fatal(err)
	}
	nodetest.TakesCable(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a"}, nodetest.CablePort)
}

func TestPart(t *testing.T) {
	c, err := nodeapi.Dial(nodeapi.ServeNode(t, "riser"), nodeapi.NodeToken)
	if err != nil {
		t.Fatal(err)
	}
	nodetest.TakesPart(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a", Link: "card1"})
}

func TestCondition(t *testing.T) {
	realnode.Need(t)
	t.Setenv(realnode.Roost, "../examples/rack/roost")
	c, err := nodeapi.Dial(nodeapi.ServeNode(t, nodetest.DetectorPlatform), nodeapi.NodeToken)
	if err != nil {
		t.Fatal(err)
	}
	nodetest.TakesCondition(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed"}, nodetest.Detector)
}

func TestLevel(t *testing.T) {
	c, err := nodeapi.Dial(nodeapi.ServeNode(t, "levels", "--bundle", "b1"), nodeapi.NodeToken)
	if err != nil {
		t.Fatal(err)
	}
	nodetest.MovesLevel(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a"}, "b2")
}

func TestRestoreBehindARequest(t *testing.T) {
	_, roost := realnode.Need(t)
	t.Setenv(realnode.Roost, nodetest.SlowRoost(t, roost))
	admin, redfish := nodeapi.ServeBoth(t, nodetest.SlowPlatform)
	c, err := nodeapi.Dial(admin, nodeapi.NodeToken)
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
	c, err := nodeapi.Dial(nodeapi.ServeNode(t, nodetest.FeedPlatform), nodeapi.NodeToken)
	if err != nil {
		t.Fatal(err)
	}
	nodetest.TakesFeeds(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a"}, nodetest.FeedSupplies)
}
