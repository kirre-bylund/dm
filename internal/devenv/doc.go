// Package devenv is the schema of a repo's dev declaration. A repo commits the
// tasks it runs in .dm/dev.kdl: the command line, the directory, the readiness
// probe and the stop policy of each one. This package reads that file, checks
// it, and resolves the defaults.
//
// The schema owns the two decisions the caller must not repeat: a command is
// shell text run by sh -c, and the readiness of a task is one of a port, an
// HTTP URL or a delay.
package devenv
