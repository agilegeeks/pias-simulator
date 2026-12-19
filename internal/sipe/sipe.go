// Package sipe simulates the electronic prescription system (SIPE, M6): allocation of
// prescription series, prevalidation, the prescribe/cancel state machine, read access for a
// fictional pharmacy and the pharmacy status report. Everything is synthetic; a document
// produced here is never usable in a pharmacy and no real drug or person data is accepted.
package sipe

import (
	"regexp"

	"github.com/agilegeeks/pias-simulator/internal/config"
	"github.com/agilegeeks/pias-simulator/internal/contracts"
	"github.com/agilegeeks/pias-simulator/internal/rules"
	"github.com/agilegeeks/pias-simulator/internal/soap"
	"github.com/agilegeeks/pias-simulator/internal/store"
)

// Service holds the dependencies of every SIPE operation.
type Service struct {
	St    *store.Store
	Cfg   *config.Config
	Reg   *contracts.Registry
	Rules func() *rules.Set
}

// Local integer codes of the EPrescriptionException / RaportariException `errorCode`.
// They are provisional and local (docs/local-codes.md); the real values are not known.
const (
	CodeXML        = 9301 // XML rejected or invalid against the route schema
	CodeUnsupAttr  = 9302 // attribute, element or value outside the supported subset
	CodeAccess     = 9303 // unknown / foreign / not shared: one answer, no disclosure
	CodeNoContract = 9304 // no contract of the required category
	CodeNotFound   = 9305 // prescription of the caller's own scope not found
	CodeNotCancel  = 9306 // transition not allowed (already cancelled, dispensed fixture)
	CodeNoResult   = 9307 // the status schema cannot represent an empty list
	CodeDates      = 9308 // startFrom after endTo
	CodeOrgUnit    = 9111 // series: org unit different from the contract's
	CodeQuantity   = 9112 // series: quantity out of range
	CodeSubUnit    = 9113 // series: unknown sub unit
	CodeCategory   = 9114 // series: category not supported
	CodeUIC        = 9115 // series: uic is not the caller's
	CodeSeriesFull = 9116 // series: the number space is exhausted
)

// MaxQuantity bounds one allocation (a block of numbers).
const MaxQuantity = 500

// Fault builds a local fault carrying the integer error code.
func Fault(code int, local, msg string) *soap.Fault {
	return &soap.Fault{HTTP: 500, Code: "Client", Message: msg, Local: local, Class: "soap_client", Raportari: &soap.Raportari{ErrorCode: code, Message: local + ": " + msg}}
}

func FaultAccess() *soap.Fault {
	f := Fault(CodeAccess, "SIM_ACCESS_DENIED", "acces refuzat")
	f.Class = "access"
	return f
}

var (
	safeTokenRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,40}$`)
	seriesRe    = regexp.MustCompile(`^[A-Za-z]{5,10}$`)
	subUnitRe   = regexp.MustCompile(`^SUB[0-9]{1,6}$`)
	reasonRe    = regexp.MustCompile(`^[A-Za-z0-9 ._,/-]{1,200}$`)
)
