// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"errors"
	"fmt"
	"os"

	"github.com/sineferro/libhootl/files/yamlfile"

	"github.com/sineferro/parliament/internal/beside"
	"github.com/sineferro/parliament/site"
)

// partKeys is a part of the site that a parliament of its own runs.
type partKeys struct {
	beside.Settings `yaml:",inline"`
	Of              []string `yaml:"of"` // the places, pods and rows that it has, or else what has its name
}

// Parts is the parts of a site, and where each runs.
type Parts struct {
	*site.Parts
	At map[string]beside.Place
}

func cutBy(f file, s *site.Site) (*site.Parts, error) {
	of := map[string][]string{}
	for name, part := range f.Parts {
		of[name] = part.Of
	}
	parts, err := s.Cut(of)
	if err != nil {
		return nil, fmt.Errorf("parts.%w", err)
	}
	return parts, nil
}

// ErrNoPart is a file of simulators that does not have a part.
var ErrNoPart = errors.New("the file has no such part")

// ReadPart gives a part of a site as the parliament that runs it has that. Of the file of simulators it reads the parts alone:
// what else that names is for the site above, as are its tokens.
func ReadPart(path, name string, s *site.Site) (*site.Site, error) {
	r, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var f file
	err = yamlfile.Read(r, maxFile, yamlfile.Head{Version: apiVersion, Kind: fileKind}, ErrConfig, &f)
	if _, is := f.Parts[name]; err == nil && !is {
		err = fmt.Errorf("parts.%s: %w", name, ErrNoPart)
	}
	var parts *site.Parts
	if err == nil {
		parts, err = cutBy(f, s)
	}
	if err != nil {
		return nil, yamlfile.At(path, err)
	}
	return parts.Site(name), nil
}
