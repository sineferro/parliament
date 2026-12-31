// SPDX-License-Identifier: BSD-3-Clause

package realnode_test

import (
	"testing"
	"time"

	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/nodetest"

	"github.com/sineferro/parliament/internal/realnode"
)

const examples = "../../examples/rack/roost"

func dial(t *testing.T, platform ...string) *nodeapi.Client {
	t.Helper()
	admin, _ := realnode.Serve(t, nil, platform...)
	c, err := nodeapi.Dial(admin, realnode.Token)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// The platforms of the example rack do what a site takes a detector and two feeds to do.
func TestExampleDetector(t *testing.T) {
	t.Parallel()
	c := dial(t, "tray", "--roost", examples)
	nodetest.TakesCondition(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed"}, "leak0")
}

func TestExampleFeeds(t *testing.T) {
	t.Parallel()
	c := dial(t, "server", "--roost", examples)
	nodetest.TakesFeeds(t, nodetest.Rig{Node: c, Pass: time.Sleep, Feed: "feed-a"},
		map[string]string{"feed-a": "psu1.power", "feed-b": "psu2.power"})
}

// The client and the tyto at hand may be of two releases, which have to go together.
func TestReal(t *testing.T) {
	t.Parallel()
	tyto, roost := realnode.Need(t)
	nodetest.Real(t, nodetest.Tyto{Program: tyto, Roost: roost, Serve: realnode.Serve, Token: realnode.Token,
		User: realnode.User, Password: realnode.Password})
}
