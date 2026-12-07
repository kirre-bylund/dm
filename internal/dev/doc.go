// Package dev is the registry of running dev commands. It holds one record file
// per run, the lock that makes a record live, the git identity of a run, and
// the supervisor that runs a command under the registry.
//
// The file is the claim and the lock is the truth: a record whose lock is free
// describes a process that died, whatever the file says. Nothing stores
// liveness or ports, because both change while the command runs.
package dev
