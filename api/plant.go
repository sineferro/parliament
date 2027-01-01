// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"context"
	"errors"
	"maps"
	"net/http"

	"github.com/sineferro/libhootl/api/operator"

	"github.com/sineferro/parliament/plant"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/snapshot"
)

// Why a call on the plant came to nothing.
const (
	noPlant      = "no-plant"
	nodeSaysThat = "node-says-that"
	siteSaysThat = "site-says-that"
	restoring    = "restoring"
)

func (s *server) plant(context.Context, *struct{}) (plant.Status, error) {
	if s.Plant == nil {
		return plant.Status{}, &refusal{status: http.StatusConflict, Reason: noPlant}
	}
	return s.Plant.Status(), nil
}

func (s *server) plantAct(ctx context.Context, in *operator.Body[plant.Act]) error {
	if s.Plant == nil {
		return &refusal{status: http.StatusConflict, Reason: noPlant}
	}
	if half := s.Keeper.Half(); half != nil {
		return &refusal{status: http.StatusConflict, Reason: snapshot.HalfRestored, Enclosures: half}
	}
	switch err := s.Plant.Do(ctx, in.Body); {
	case errors.Is(err, plant.ErrOutside):
		return &refusal{status: http.StatusConflict, Reason: nodeSaysThat}
	case errors.Is(err, plant.ErrBus):
		return &refusal{status: http.StatusConflict, Reason: siteSaysThat, Detail: "facts/bus breaks a bus and mends it"}
	case errors.Is(err, plant.ErrEnclosure):
		return &refusal{status: http.StatusConflict, Reason: siteSaysThat, Detail: "facts/enclosure takes an enclosure out"}
	case errors.Is(err, plant.ErrRestoring):
		return &refusal{status: http.StatusConflict, Reason: restoring}
	case errors.Is(err, plant.ErrAway):
		return &refusal{status: http.StatusBadGateway, Reason: reconcile.NoAnswer}
	case err != nil: // its text is of what the caller wrote and of the names in the plant
		return &refusal{status: http.StatusBadRequest, Reason: "invalid", Detail: err.Error()}
	}
	return nil
}

// heat is what the plant says for questions in GraphQL, nil without one.
func (s *server) heat() func() plant.Status {
	if s.Plant == nil {
		return nil
	}
	return s.Plant.Status
}

// notByTheClock goes with each temperature of a room.
const notByTheClock = "Good for which way it goes, and not for how fast."

// onLines is what is told of the lines that a feed or an outlet is on.
var onLines = map[string]string{
	"line":         "The line that it is on, or the two that it is between, as `L1` and `L1-L2`. Left out if it has three.",
	"lines":        "What each of its three lines carries, from L1. Left out in a plant that names no line.",
	"volts":        "What it gets, of a PDU whose volts are known: to neutral, or between its two lines. 0 without power.",
	"voltsBetween": "The same between two of its three lines.",
	"amps":         "The amperes, of a PDU whose volts are known, on one line or between two.",
}

// with is of and what else there is.
func with(of, more map[string]string) map[string]string {
	of = maps.Clone(of)
	maps.Copy(of, more)
	return of
}

// ofThePlant is what the members of updraft's types are, as a reader of the document has them.
var ofThePlant = map[string]map[string]string{
	"PlantStatus": {
		"seconds": "How long the plant has run, in its own seconds.",
		"feeds": "Power, by the name of the feed or bus. The banks and the outlets of PDUs are feeds too, as `strip-a/bank1` " +
			"and `strip-a/5`.",
		"pdus":   "The PDUs, by name. What all of one draws is at the feed of its name.",
		"probes": "The probes that read a temperature somewhere, by name.",
		"rooms":  "Air, by the name of the hall.", "racks": "The air behind the machines, by the name of the rack.",
		"devices": "What each enclosure gets and does, by its name.", "loops": "Coolant, by the name of the loop.",
		"capping": "The programs that cap enclosures, by name.",
		"jobs":    "The jobs that load enclosures together, by name.",
	},
	"CappingStatus": {
		"off": "Whether it is switched off.", "watts": "What it holds draws now.", "limit": "The watts that it keeps to.",
		"capped": "How many enclosures it caps.", "short": "The watts above its target that its last cut did not find.",
	},
	"JobStatus": {
		"runs": "Whether it runs.",
		"load": "The load that it puts on its enclosures now, or its mean if it swings within a step.",
	},
	"FeedStatus": with(onLines, map[string]string{"live": "Whether it has power.", "watts": "What is drawn from it.",
		"off": "Whether somebody switched it off.", "pdu": "The PDU that it is a bank or an outlet of.",
		"breaker": "Its breaker, if it has one.", "ups": "What it does as a UPS, if it is one.",
		"transfer":  "Where its transfer switch stands, if it is behind one.",
		"generator": "What it does as a generator, if it is one.",
	}),
	"TransferStatus": {
		"on": "The feed that it takes its power from, if that has any.", "other": "Whether that is the second one.",
	},
	"GeneratorStatus": {
		"runs":   "Whether it runs, and so can give power.",
		"starts": "The seconds until it does. Left out while no transfer switch calls for it, and once it runs.",
	},
	"LineStatus": {
		"line": "Which one it is.", "watts": "What it carries, half of what is between it and another.",
		"load": "Its current, as a part of what the breaker may carry on it. 0 without a breaker.",
		"amps": "Its amperes, of a PDU whose volts are known.",
	},
	"PDUStatus": {
		"banks": "Its banks, from the first.", "outlets": "Its outlets, from the one with the number 1.",
		"probes": "The probes that are plugged into it, by name.",
	},
	"OutletStatus": with(onLines, map[string]string{
		"on": "Whether nobody switched it off.", "live": "Whether it has power.", "watts": "What is drawn from it.",
		"of": "What is plugged in, by its name.", "bank": "The bank that it is in, from 1. Left out if it is in none.",
	}),
	"ProbeStatus": {
		"temperature": "What it shows, in C. Left out if it is off or without power.",
		"at":          "What it hangs at: a rack, a hall, an aisle, an air handler or a loop.", "side": "On which side of that.",
		"ru":     "The unit of the rack that it hangs at.",
		"offset": "How far from there: to the right, away from the rack and up, in m.",
		"feed":   "The feed without which it reads nothing.",
	},
	"UPSStatus": {
		"gives": "The watts that it gives.", "onBattery": "Whether it lives on its battery.",
		"off": "Whether its limit has switched it off.", "charge": "What is left in its battery, 0 to 1.",
		"bridges": "The seconds until it is dark if its feed is lost now, or stays lost, and its load stays, by its charge and " +
			"its maker's times. Left out if it never is, and once it is off.",
	},
	"BreakerStatus": {
		"open": "Whether it is open.", "load": "The load, as a part of its rating.",
		"warms": "The steady load that would warm it as much, where its load goes up and down within a step.",
		"early": "How warm it is by the early reading of its curve, as a part of what opens it. The readings are two " +
			"assumptions, and no bounds.",
		"late": "The same by the late reading.",
		"opensEarly": "The seconds until the early reading opens it, by its maker's curve and if the load stays as it is. No " +
			"forecast: the breaker may take less or more. Left out if it never does.",
		"opensLate":     "The same for the late reading.",
		"outsidePoints": "Whether the curve says nothing of this load, so that those times mean nothing.",
	},
	"RoomStatus": {
		"temperature": "The open room, in C. " + notByTheClock,
		"aisles":      "Its contained aisles, and those in front of and behind each row.",
		"airHandlers": "What cools it, by name.",
		"outOfRange": "Whether there is no answer for it, as a closed aisle gets no air, or air is too hot or too cold for the " +
			"equations. What is told of it is then no answer.",
	},
	"AisleStatus": {"temperature": "Its air, in C. " + notByTheClock, "push": "The Pa by which its air helps the machines."},
	"AirHandlerStatus": {
		"flow": "The m3/s that it blows.", "return": "The air that comes to it, in C.", "supply": "The air that it gives, in C.",
		"watts": "The heat that its water takes.",
	},
	"RackStatus": {
		"behind": "The air behind its machines, in C.", "out": "The same past its door, in C.",
		"door": "The heat that the water of its door takes, in W. Left out without one.",
	},
	"DeviceStatus": {
		"live": "Whether it has power.", "watts": "What it draws.", "inlet": "The air that it breathes, in C.",
		"inletSensor": "What the sensor at its inlet shows, in C, which may be warmer than what it breathes.",
		"flow":        "The m3/s of air that pass it. Left out if it has none.",
		"free":        "What the same speed of its fans would move with nothing in the way.",
		"coolant":     "The l/min of each of its circuits.",
		"parts":       "What the sensor of each part shows, in C, where updraft works the enclosure out.",
		"cap":         "The watts that the programs of the plant let it draw in all. Left out if none caps it.",
		"supplies":    "By name, its supplies, if one has a limit, goes on for a while without its feed or is broken.",
		"outOfRange":  "Whether something in it is too hot or too cold for the equations.",
	},
	"SupplyStatus": {"load": "Its load, as a part of what it can give.", "off": "Whether its limit has switched it off.",
		"failed": "Whether somebody broke it."},
	"LoopStatus": {
		"supply": "What it gives, in C.", "return": "What comes back, in C.", "flow": "The l/min that go round.",
		"speed": "The speed of the pumps that run.", "push": "Their pressure, in kPa.",
		"watts": "The heat that its water takes.", "wet": "Whether it is so cold that water forms on it.",
		"set": "The C that it is to give.", "pumps": "Its pumps, from the one with the number 1.",
		"far":    "The water, or the coolant of another loop, that takes its heat. Left out if chillers do.",
		"probes": "The probes in it, by name.", "chillers": "Its chillers, from the one with the number 1, if it has any.",
		"chillerWatts": "What these draw.",
	},
	"PumpStatus": {
		"runs": "Whether it runs. One that has power and is not off waits.", "live": "Whether it has power.",
		"off": "Whether somebody stopped it.",
	},
	"ChillerStatus": {
		"runs": "Whether it cools.", "live": "Whether it has power.", "off": "Whether somebody stopped it.",
		"waits": "The seconds with power until it cools again.",
	},
	"FarStatus": {
		"supply": "How it comes, in C.", "return": "How all of it leaves, in C. Left out if none flows.",
		"flow": "The l/min that come.",
	},
	"Filled": {"place": "Where the number belongs in the plant.", "is": "What updraft took for it."},
}
