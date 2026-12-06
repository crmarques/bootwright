//go:build linux && amd64

package contextfs

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/internal/canonicaljson"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
)

type recordPart string

const (
	partReservations recordPart = "host reservations"
	partBindings     recordPart = "bindings"
	partToolSources  recordPart = "tool sources"
	partToolAreas    recordPart = "tool areas"
)

const reservationsRemedy = "take back a context this host no longer needs with bootwright destroy --context <name>, or delete it with bootwright context delete --name <name> --purge, then repeat the apply"

const namedContexts = 3

func encodeControllerRecord(value prerequisites.HostState, areas []controllerBundleReservation, part recordPart) ([]byte, error) {
	record := controllerRecord(value, areas)
	data, err := encodeRecord(record, maxControllerState)
	if !errors.Is(err, errEncodingLimit) {
		return data, err
	}
	needed := "more than " + strconv.Itoa(maxControllerState)
	if full, encodeErr := canonicaljson.Encode(record, canonicaljson.Line); encodeErr == nil {
		needed = strconv.Itoa(len(full) - 1)
	}
	message := "this change would take the controller record to " + needed + " bytes, past its " + strconv.Itoa(maxControllerState) + "-byte bound, with its " + string(part)
	switch part {
	case partReservations:
		return nil, controllerFailure("controller.conflict", message+" held mostly by "+heaviest(contextsHolding(value, part)), reservationsRemedy)
	case partBindings:
		return nil, controllerFailure("controller.conflict", message+" held by "+heaviest(contextsHolding(value, part)), reservationsRemedy)
	case partToolSources:
		return nil, controllerFailure("controller.conflict", message+" that no command of this build frees", toolSourcesRemedy)
	}
	return nil, controllerFailure("controller.conflict", message, clientBoundRemedy)
}

func contextsHolding(value prerequisites.HostState, part recordPart) map[string]int {
	held := map[string]int{}
	switch part {
	case partReservations:
		for _, reservation := range value.Reservations {
			held[reservation.Context]++
		}
	case partBindings:
		for _, binding := range value.Bindings {
			held[binding.Context]++
		}
	}
	return held
}

func heaviest(held map[string]int) string {
	names := make([]string, 0, len(held))
	for name := range held {
		names = append(names, name)
	}
	slices.SortFunc(names, func(x, y string) int {
		if held[x] != held[y] {
			return held[y] - held[x]
		}
		return strings.Compare(x, y)
	})
	named := make([]string, 0, namedContexts)
	for _, name := range names[:min(len(names), namedContexts)] {
		named = append(named, name+" ("+strconv.Itoa(held[name])+")")
	}
	if len(named) == 0 {
		return "no context"
	}
	return strings.Join(named, ", ")
}
