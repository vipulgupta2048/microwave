// Package vm owns the VM lifecycle: up (restore the warm state onto a
// throwaway overlay, return once SSH works), down (graceful QMP quit, then
// kill), status, stale cleanup, and the detached supervisor that owns QEMU.
package vm

import (
	"github.com/vipulgupta2048/microwave/internal/lock"
	"time"
)

// Phase is a step of Up.
type Phase string

// The phases Up reports through UpOptions.OnPhase, in order.
const (
	PhasePrepare Phase = "prepare"
	PhaseRestore Phase = "restore"
	PhaseSSH     Phase = "ssh"
	PhaseClock   Phase = "clock"
	PhaseReady   Phase = "ready"
)

// UpOptions configures Up.
type UpOptions struct {
	// VNC listens on 127.0.0.1 with a random password (see Ready).
	VNC bool
	// Offline restricts the guest's network to the SSH forward.
	Offline bool
	// Cold boots the base image instead of restoring the warm state.
	Cold bool
	// OnPhase is called when a phase finishes, with the time since Up
	// started. May be nil.
	OnPhase func(Phase, time.Duration)
}

// Ready is what a started VM looks like; the *Ms fields are cumulative
// milliseconds since Up started.
type Ready struct {
	PrepareMs   int64 `json:"prepareMs"`
	QMPMs       int64 `json:"qmpMs"`
	RestoreMs   int64 `json:"restoreMs"`
	SSHReadyMs  int64 `json:"sshReadyMs"`
	TotalMs     int64 `json:"totalMs"`
	SSHMaster   bool  `json:"sshMaster"`
	ClockSynced bool  `json:"clockSynced"`
	// Cold is a fresh boot of the base image (no saved state, real clock).
	Cold    bool `json:"cold,omitempty"`
	SSHPort int  `json:"sshPort"`
	VNCPort int  `json:"vncPort,omitempty"`
	// VNCPassword is random per start and never serialized; it lives in
	// config.Paths().VNCPassword (0600).
	VNCPassword string `json:"-"`
	// StaleKilled lists leftovers of a crashed run that Up cleaned first.
	StaleKilled []int `json:"staleKilled,omitempty"`
}

// DownResult is what Down did.
type DownResult struct {
	TeardownMs int64
	// Leftover are QEMU pids that survived the teardown.
	Leftover []int
}

// StatusInfo is the VM, lock and image state.
type StatusInfo struct {
	Running       bool
	Ready         *Ready
	QEMUPid       int
	SupervisorPid int
	StartedAt     int64
	StrayQEMU     []int
	Users         []lock.Holder
	Keep          bool
	Image         *ImageMeta
}

// ImageMeta describes the built image; the warm state is only valid for
// the RAM it was saved with.
type ImageMeta struct {
	MemMB      int    `json:"memMb"`
	CPUs       int    `json:"cpus"`
	QEMU       string `json:"qemu"`
	ColdBootMs int64  `json:"coldBootMs"`
	SaveMs     int64  `json:"saveMs"`
	StateBytes int64  `json:"stateBytes"`
	BuiltAt    string `json:"builtAt"`
	Version    string `json:"version"`
}
