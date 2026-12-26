// SPDX-License-Identifier: BSD-3-Clause

package platforms

import (
	"runtime/debug"
	"slices"

	"github.com/sineferro/roost/yamlfile"
)

// Format is the format of a roost that is read here.
const Format = yamlfile.APIVersion

// Version is that of the roost whose rules a roost is read by here, "" where the build does not know it.
func Version() string {
	info, is := debug.ReadBuildInfo()
	if !is {
		return ""
	}
	i := slices.IndexFunc(info.Deps, func(m *debug.Module) bool { return m.Path == "github.com/sineferro/roost" })
	if i < 0 || info.Deps[i].Replace != nil {
		return ""
	}
	return info.Deps[i].Version
}
