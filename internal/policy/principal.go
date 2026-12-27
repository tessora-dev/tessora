// Package policy defines authenticated service context. Wire requests
// never select the actor, tenant or worker pool.
package policy

import "regexp"

type Principal struct {
	Tenant, Namespace, Actor, Pool string
	Role                           string
}

var routingID = regexp.MustCompile("^[a-z0-9_-]+$")

var extensionPool = regexp.MustCompile("^dp_[0-9a-f]{64}$")

func (p Principal) Valid() bool {
	return routingID.MatchString(p.Tenant) && p.Namespace != "" && p.Actor != "" && (p.Pool == "" || p.Pool == "echo" || p.Pool == "length" || extensionPool.MatchString(p.Pool))
}
