// SPDX-License-Identifier: BSD-3-Clause

package site

import "slices"

// Level is what the places of a site are summed up by.
type Level string

// The levels. A rack, and any other place, is a Place, and so is a hall.
const (
	OfPlace Level = "places"
	OfRow   Level = "rows"
	OfPod   Level = "pods"
)

// Within is the places that an enclosure is in, all the way up, and in a hall its row and its pods, each as `hall/name`.
func (s *Site) Within(enclosure string) map[Level][]string {
	all := map[Level][]string{}
	for name := s.Enclosures[enclosure].At.Place; name != ""; name = s.Places[name].In {
		all[OfPlace] = append(all[OfPlace], name)
		p := s.Places[name]
		if p.Row == "" {
			continue
		}
		all[OfRow] = append(all[OfRow], p.In+"/"+p.Row)
		if hall := s.Halls[p.In]; hall != nil {
			for _, pod := range hall.Pods {
				for _, at := range pod.Stands {
					if at.Row == p.Row && at.Number == p.Number && !slices.Contains(all[OfPod], p.In+"/"+pod.Name) {
						all[OfPod] = append(all[OfPod], p.In+"/"+pod.Name)
					}
				}
			}
		}
	}
	return all
}
