// Package agent runs tap guard tenants as a long-lived process for callers
// that cannot hold them, such as a CNI plugin, which runs once for each
// command. The agent keeps a record of each attachment, so that after a
// restart it adopts the pinned state of every guest and resumes address
// learning and expiry. It serves a small JSON protocol on a Unix socket.
package agent
