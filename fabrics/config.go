// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/network"
	"github.com/sineferro/flightpath/network/ether"
	"github.com/sineferro/flightpath/network/ib"
	"github.com/sineferro/flightpath/network/nvlink"
	"github.com/sineferro/flightpath/yamlfile"

	"github.com/sineferro/parliament/internal/secret"
	"github.com/sineferro/parliament/site"
)

const (
	apiVersion = "parliament/v0"
	fileKind   = "Networks"

	maxFile        = 1 << 20
	defaultRestart = 5 * time.Second
)

// ErrConfig is a file of networks that is not as one is written. The error says where, too.
var ErrConfig = errors.New("not as a file of networks is written")

// errNamed is of a file of networks that is as one is written, where one that it names is not.
var errNamed = errors.New("the file that it names cannot be used")

// ErrOpen is the file of a secret that others than its owner can read or write.
var ErrOpen = network.ErrExposed

// Config is the networks that are to run inside, by name.
type Config struct {
	restart  time.Duration
	networks map[string]configured
}

// configured has one of the three, and the ports are as the site has them.
type configured struct {
	ethernet   *ether.Config
	infiniband *ib.Config
	nvlink     *nvlink.Config

	has func(fabric.End) bool // whether a port is of the site's network of the name
}

type file struct {
	APIVersion string              `yaml:"apiVersion"`
	Kind       string              `yaml:"kind"`
	Restart    *time.Duration      `yaml:"restart"`
	Networks   map[string]fileKeys `yaml:"networks"`
}

// fileKeys has what flightpath takes of each kind, by flightpath's names, so that a setting has one meaning, one default and one
// check in both programs.
type fileKeys struct {
	Ethernet   *ether.Settings  `yaml:"ethernet"`
	Infiniband *ib.Settings     `yaml:"infiniband"`
	NVLink     *nvlink.Settings `yaml:"nvlink"`
}

// reader reads the parts of a file, and has the first thing that is wrong.
type reader struct {
	dir       string // of the file, which relative paths are of
	elsewhere bool   // whether the files that it names are on another computer
	insecure  bool   // whether the files of tokens and keys are taken though others can read them
	err       error
}

func (r *reader) broken(where, format string, args ...any) {
	if r.err == nil {
		r.err = fmt.Errorf("%s: %w: %s", where, ErrConfig, fmt.Sprintf(format, args...))
	}
}

// failed is of the settings of a network, whose error has the key that is wrong, and of what they break.
func (r *reader) failed(where string, rule, err error) {
	if of, is := errors.AsType[*network.SettingError](err); is {
		where, err = where+"."+of.Setting, of.Err
	}
	if r.err == nil && err != nil {
		r.err = fmt.Errorf("%s: %w: %w", where, rule, err)
	}
}

// ReadConfig reads the file of the networks of a site, whose own file has the other name, and the files that it names but for
// programs. A relative path in it is of its own directory. With insecure it takes tokens and keys that others can read, and else
// gives ErrOpen.
func ReadConfig(path, siteFile string, s *site.Site, insecure bool) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	whole, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	c, err := read(f, &reader{dir: filepath.Dir(whole), insecure: insecure})
	if err == nil {
		err = c.fit(s, siteFile)
	}
	if err != nil {
		return nil, yamlfile.At(path, err)
	}
	return c, nil
}

// CheckForLab holds the text of a file of networks to a site for a lab to run them. The files that it names are those of the
// lab's container, so their paths have to be whole, and what they hold is seen there.
func CheckForLab(text []byte, siteFile string, s *site.Site) error {
	// The lab puts the address of its container there, which is not of loopback.
	text = bytes.ReplaceAll(text, []byte("ADDRESS:"), []byte("192.0.2.1:"))
	c, err := read(bytes.NewReader(text), &reader{elsewhere: true})
	if err != nil {
		return err
	}
	return c.fit(s, siteFile)
}

func read(r io.Reader, b *reader) (*Config, error) {
	var f file
	if err := yamlfile.Read(r, maxFile, yamlfile.Head{Version: apiVersion, Kind: fileKind}, ErrConfig, &f); err != nil {
		return nil, err
	}
	c := &Config{restart: defaultRestart, networks: map[string]configured{}}
	if len(f.Networks) == 0 {
		b.broken("networks", "there are none")
	}
	if f.Restart != nil {
		if c.restart = *f.Restart; c.restart < 0 {
			b.broken("restart", "%v is before now", c.restart)
		}
	}
	for _, name := range sortedKeys(f.Networks) {
		where := "networks." + name
		if !site.IsName(name) {
			b.broken(where, "%q is not lower-case letters, digits and inner hyphens", name)
		}
		c.networks[name] = b.network(where, f.Networks[name])
	}
	if b.err != nil {
		return nil, b.err
	}
	return c, nil
}

func (r *reader) network(where string, f fileKeys) (c configured) {
	kinds := 0
	if f.Ethernet != nil {
		kinds++
		of, err := f.Ethernet.Config(r.dir)
		r.failed(where+".ethernet", ErrConfig, err)
		if r.elsewhere {
			for _, text := range f.Ethernet.Sockets {
				_, path, _ := strings.Cut(text, "=")
				r.whole(where+".ethernet.sockets", path)
			}
		}
		c.ethernet = &of
	}
	if f.Infiniband != nil {
		kinds++
		if r.elsewhere {
			r.leaveInfiniband(where+".infiniband", f.Infiniband)
		}
		r.failed(where+".infiniband", ErrConfig, f.Infiniband.Check())
		if u := f.Infiniband.UFM; u != nil {
			u.InsecureFiles = r.insecure
			r.closed(where+".infiniband.ufm.key", u.Key)
		}
		of, err := f.Infiniband.Config(r.dir)
		r.failed(where+".infiniband", errNamed, err)
		c.infiniband = &of
	}
	if f.NVLink != nil {
		kinds++
		if r.elsewhere {
			r.leaveNVLink(where+".nvlink", f.NVLink)
		}
		r.failed(where+".nvlink", ErrConfig, f.NVLink.Check())
		r.closed(where+".nvlink.nmxc.key", f.NVLink.NMXC.Key)
		of, err := f.NVLink.Config(r.dir)
		r.failed(where+".nvlink", errNamed, err)
		c.nvlink = &of
	}
	if kinds != 1 {
		r.broken(where, "%d of ethernet, infiniband and nvlink, not 1", kinds)
	}
	return c
}

// closed refuses a key that others can read, which flightpath leaves to who embeds it. That there is none is flightpath's to
// tell.
func (r *reader) closed(where, path string) {
	if path == "" || r.insecure {
		return
	}
	path = network.Path(r.dir, path)
	if is, err := os.Stat(path); err == nil && !secret.Closed(is) {
		r.failed(where, errNamed, fmt.Errorf("%s %w: chmod 600", path, ErrOpen))
	}
}

// leaveInfiniband checks the settings, and takes out the files that only the other computer can read.
func (r *reader) leaveInfiniband(where string, f *ib.Settings) {
	for _, p := range []struct{ key, path string }{{"ibsim", f.Ibsim}, {"opensm", f.OpenSM}, {"saquery", f.SAQuery}} {
		if strings.Contains(p.path, "/") { // any other is looked for in PATH
			r.whole(where+"."+p.key, p.path)
		}
	}
	r.whole(where+".umad2sim", f.Umad2sim)
	if u := f.UFM; u != nil {
		r.whole(where+".ufm.tokenFile", u.TokenFile)
		r.whole(where+".ufm.cert", u.Cert)
		r.whole(where+".ufm.key", u.Key)
	}
	r.failed(where, ErrConfig, f.Check())
	f.UFM = nil
}

func (r *reader) leaveNVLink(where string, f *nvlink.Settings) {
	r.whole(where+".nmxc.cert", f.NMXC.Cert)
	r.whole(where+".nmxc.key", f.NMXC.Key)
	r.whole(where+".nmxc.clientCA", f.NMXC.ClientCA)
	r.failed(where, ErrConfig, f.Check())
	f.NMXC = nvlink.NMXCSettings{} // without them only an address of loopback is taken
}

func (r *reader) whole(where, path string) {
	if path != "" && !filepath.IsAbs(path) {
		r.broken(where, "%q is no whole path, and it is one of the lab's container", path)
	}
}

// Programs is nil if the programs that the networks need are on this computer.
func (c *Config) Programs() error {
	for _, name := range sortedKeys(c.networks) {
		of := c.networks[name].infiniband
		if of == nil {
			continue
		}
		for _, p := range []struct{ key, path string }{{"ibsim", of.Ibsim}, {"opensm", of.OpenSM}, {"saquery", of.SAQuery}} {
			if _, err := exec.LookPath(p.path); err != nil && p.path != "" {
				return missing(name, p.key, p.path)
			}
		}
		if _, err := os.Stat(of.Umad2sim); err != nil {
			return missing(name, "umad2sim", of.Umad2sim)
		}
	}
	return nil
}

func missing(network, key, path string) error {
	return fmt.Errorf("networks.%s.infiniband.%s: %s is not there, or cannot be run. ibsim and OpenSM are programs of others, "+
		"which neither parliament nor its image of a lab has: install them, or run an image that you add them to",
		network, key, path)
}
