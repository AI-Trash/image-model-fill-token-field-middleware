package filler

import (
	"context"
	"net/http"
)

type RequestMatch interface {
	FillerRequestMatch()
}

type RequestContext interface {
	FillerRequestContext()
}

type ResponseObservation struct {
	UsageBearing bool
	Terminal     bool
	Images       int64
}

type ResponseObserver interface {
	Observe(response []byte) (ResponseObservation, error)
	FillMissing(response []byte) ([]byte, bool, error)
}

type Filler interface {
	MatchRequest(request *http.Request) (RequestMatch, bool)
	ParseRequest(context.Context, RequestMatch, []byte) (RequestContext, error)
	NewResponseObserver(context.Context, RequestContext) (ResponseObserver, error)
}

type Selection struct {
	Filler Filler
	Match  RequestMatch
}

type Registry struct {
	fillers []Filler
}

func NewRegistry(fillers ...Filler) *Registry {
	registered := make([]Filler, len(fillers))
	copy(registered, fillers)
	return &Registry{fillers: registered}
}

func (registry *Registry) MatchRequest(request *http.Request) (Selection, bool) {
	for _, registered := range registry.fillers {
		match, ok := registered.MatchRequest(request)
		if ok {
			return Selection{Filler: registered, Match: match}, true
		}
	}
	return Selection{}, false
}
