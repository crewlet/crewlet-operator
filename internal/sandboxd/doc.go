// Package sandboxd is crewlet-sandboxd, the box service that ships with the
// operator: it serves Crewlet's remote box protocol (internal/boxproto) to
// the engines of every company whose class names it (EngineClass
// spec.boxService, ADR-0014), and makes each box a pod in the company's boxes
// namespace.
//
// # Accounts
//
// A company is an account: a Secret the operator keeps in the service's
// namespace (internal/boxaccount), which names the company's boxes namespace
// and limits and holds the digest of every token its engine may present. The
// service watches those Secrets alone and finds a request's account by its
// token's digest. A box is found in its account's boxes namespace and nowhere
// else, so every other account is told it is gone and lists none of it.
//
// # Boxes
//
// A box is a pod named by its id, under the account's RuntimeClass, image and
// size, requesting what it is limited to, running as the engine image's user
// with the restricted Pod Security level's settings and no token of the
// cluster's. Its first process is the agent's init, which the service's own
// image copies into the box, so a box of any image runs it; its environment,
// which holds the run's credentials, is a Secret the pod owns, never its
// spec. What the protocol says of a box (its owner, run, leases and whether
// it is paused) is held in the pod's annotations, so the service keeps
// nothing a restart would lose but when each box was last touched: a box it
// has not seen since it started counts as touched when first seen, which
// extends a lease by one lease at most.
//
// Every operation in a box is one exec of its agent through the API server
// (internal/boxagent), never a connection to the box: a box needs no
// listener, and the policy that keeps a box from everything but its engine
// keeps it from the service too. A paused box takes no operation that would
// read it.
//
// Code in a box runs as its agent's user and can write to the agent's stdout
// and stderr, so the service trusts neither: it reads one answer line of a
// bounded size and a read's bytes up to the size answered, ends an operation
// that writes more, and counts what reaches stderr without keeping any of it.
// Nor does it wait on a box: an answer begun is read whole within the stream
// timeout, each write to the agent is taken within it, every operation ends
// at the operation timeout, and the bytes of answers being read are bounded
// for each account below the bound across every account, so an account whose
// boxes stall their answers holds none of the room the others read in.
//
// # Limits
//
// A create is refused at_capacity, which holds the engine's run until a box
// goes, when the account has as many boxes as its class allows, when the
// service runs as many as it may across every account (--max-boxes), and
// when no node has room for the box's pod or the namespace's quota none for
// it. A box that cannot start otherwise (its image cannot be pulled, say) is
// removed and answered unavailable.
//
// # Sweeps and reports
//
// Every sweep reads each account's boxes, removes those untouched for their
// lease (running or paused), and writes the account's report: its boxes now
// and its totals (boxes made, creates refused at capacity, seconds its boxes
// existed), in a ConfigMap of the service's namespace named as the account,
// which the operator reads. A restarted service carries the totals on from
// the reports, each to the account of its UID alone, so a Company created
// again under the same name starts its own. The sweep then drops what the
// service holds of every account it no longer has: the count of its boxes,
// which would otherwise hold their places under --max-boxes, the touches of
// its boxes, its totals and its report.
//
// One replica serves: the leases and the counts behind the limits are its
// own, and two would each admit a box the other's count already holds.
package sandboxd
