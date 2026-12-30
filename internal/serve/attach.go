// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	"go.yaml.in/yaml/v3"

	"github.com/sineferro/libhootl/files/secret"

	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
)

const (
	tokensPause = time.Second // between two looks at the file of the attached nodes' tokens, while a node refuses its own
	everyOther  = "*"         // in that file, each enclosure that has no line of its own
)

// What is wrong with the file of the attached nodes' tokens. None quotes it but for the enclosures of the site: a key may be a
// token that somebody wrote the wrong way round.
var (
	ErrForm = errors.New("serve: the attached nodes' tokens are one token, or a YAML map of enclosures, each to its token or " +
		"to a map of token, readToken, user and password")
	ErrTwice = errors.New("serve: an enclosure is there twice among the attached nodes' tokens")
	ErrSame  = errors.New("serve: a readToken of an attached node is a token there too, which may do everything")
)

// access is how an attached enclosure is reached: in the file its token alone, or a map.
type access struct {
	Token     string
	ReadToken string `yaml:"readToken"` // for what is read for whoever may only read
	User      string
	Password  string
}

func (a *access) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		return n.Decode(&a.Token)
	}
	if n.Kind != yaml.MappingNode {
		return ErrForm
	}
	for i := 0; i < len(n.Content); i += 2 {
		if !slices.Contains([]string{"token", "readToken", "user", "password"}, n.Content[i].Value) {
			return ErrForm
		}
	}
	type members access
	return n.Decode((*members)(a))
}

// attachTokens reads the tokens, and the readTokens and logins that are there, for the attached enclosures of a site. Names
// that the site does not have are passed over, so that one file can be that of several sites.
func attachTokens(path string, insecure bool, s *site.Site) (tokens, readers map[string]string, logins map[string]fleet.Login,
	err error) {
	b, err := secret.Files{TakeOpen: insecure}.Read(path, maxSecret)
	if err != nil {
		return nil, nil, nil, err
	}
	var file yaml.Node
	if yaml.Unmarshal(b, &file) != nil || len(file.Content) != 1 { // the parser's own words may quote a token
		return nil, nil, nil, ErrForm
	}
	top := file.Content[0]
	if top.Kind == yaml.ScalarNode {
		top = &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Value: everyOther}, top}}
	} else if top.Kind != yaml.MappingNode {
		return nil, nil, nil, ErrForm
	}
	named, everything := map[string]access{}, map[string]bool{}
	for i := 0; i < len(top.Content); i += 2 {
		key, a := top.Content[i], access{}
		where := fmt.Sprintf("line %d", key.Line)
		if _, is := s.Enclosures[key.Value]; is || key.Value == everyOther {
			where = key.Value
		}
		if key.Kind != yaml.ScalarNode || top.Content[i+1].Decode(&a) != nil {
			return nil, nil, nil, fmt.Errorf("%w: %s", ErrForm, where)
		}
		a.Token = strings.TrimRightFunc(a.Token, unicode.IsSpace)
		if secret.CheckToken(a.Token) != nil {
			return nil, nil, nil, fmt.Errorf("%w: %s", secret.ErrToken, where)
		}
		a.ReadToken = strings.TrimRightFunc(a.ReadToken, unicode.IsSpace)
		if a.ReadToken != "" && secret.CheckToken(a.ReadToken) != nil {
			return nil, nil, nil, fmt.Errorf("%w: %s", secret.ErrToken, where)
		}
		everything[a.Token] = true
		if (a.User == "") != (a.Password == "") {
			return nil, nil, nil, fmt.Errorf("%w: %s has a user or a password alone", ErrForm, where)
		}
		names := []string{key.Value}
		if strings.ContainsAny(key.Value, "{}") {
			if names, err = site.Expand(key.Value, site.MaxEnclosures); err != nil {
				return nil, nil, nil, fmt.Errorf("%w: %s has no range of enclosures", ErrForm, where)
			}
		}
		for _, name := range names {
			if _, is := named[name]; is {
				return nil, nil, nil, fmt.Errorf("%w: %s", ErrTwice, where)
			}
			named[name] = a
		}
	}
	for _, a := range named {
		if everything[a.ReadToken] {
			return nil, nil, nil, ErrSame
		}
	}
	tokens, readers, logins = map[string]string{}, map[string]string{}, map[string]fleet.Login{}
	for name, e := range s.Enclosures {
		a, is := named[name]
		if !is {
			a, is = named[everyOther]
		}
		if e.Attach == "" || !is {
			continue
		}
		tokens[name] = a.Token
		if a.ReadToken != "" {
			readers[name] = a.ReadToken
		}
		if a.User != "" {
			logins[name] = fleet.Login{User: a.User, Password: a.Password}
		}
	}
	return tokens, readers, logins, nil
}

// refusals tells of the nodes that refuse their tokens, and reads the file of these again while there are any, until ctx ends: a
// Secret of Kubernetes changes in its place. The keeper goes on asking, so a node joins as soon as its token is right.
func (s *running) refusals(ctx context.Context) {
	told, wrong := "", ""
	for {
		pause := s.cfg.Fleet.Clock.NewTimer(tokensPause)
		select {
		case <-pause.C():
		case <-ctx.Done():
			pause.Stop()
			return
		}
		_, not := s.keeper.Nodes()
		maps.DeleteFunc(not, func(_, state string) bool { return state != reconcile.TokenRefused })
		names := strings.Join(slices.Sorted(maps.Keys(not)), " ")
		if names != told && names != "" {
			s.cfg.Log.Warn("nodes refuse their tokens, whose file is read until they do not", "enclosures", names,
				"file", s.cfg.AttachTokens)
		}
		told = names
		if names == "" {
			continue
		}
		tokens, _, logins, err := attachTokens(s.cfg.AttachTokens, s.cfg.InsecureFiles, s.cfg.Fleet.Site)
		if err == nil {
			err = s.fleet.Reaccess(tokens, logins)
		}
		is := ""
		if err != nil {
			is = err.Error()
		}
		if is != wrong && is != "" {
			s.cfg.Log.Error("the attached nodes' tokens stay as they were", "error", err)
		}
		wrong = is
	}
}
