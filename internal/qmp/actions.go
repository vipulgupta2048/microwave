package qmp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

func sleepCtx(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// WaitForMigration polls query-migrate until it completes or fails.
func WaitForMigration(ctx context.Context, c *Client, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		raw, err := c.Execute(ctx, "query-migrate", nil)
		if err != nil {
			return err
		}
		var info struct {
			Status    string `json:"status"`
			ErrorDesc string `json:"error-desc"`
		}
		if err := json.Unmarshal(raw, &info); err != nil {
			return fmt.Errorf("query-migrate: %w", err)
		}
		switch info.Status {
		case "completed":
			return nil
		case "failed":
			desc := info.ErrorDesc
			if desc == "" {
				desc = "unknown"
			}
			return fmt.Errorf("migration failed: %s", desc)
		}
		if err := sleepCtx(ctx, 100*time.Millisecond); err != nil {
			return err
		}
	}
	return errors.New("migration timed out")
}

// WaitRunning polls query-status until the guest runs. After an -incoming
// restore the VM sits in postmigrate/paused until a "cont".
func WaitRunning(ctx context.Context, c *Client, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		raw, err := c.Execute(ctx, "query-status", nil)
		if err != nil {
			return err
		}
		var status struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(raw, &status); err != nil {
			return fmt.Errorf("query-status: %w", err)
		}
		switch status.Status {
		case "running":
			return nil
		case "postmigrate", "paused":
			if _, err := c.Execute(ctx, "cont", nil); err != nil {
				return err
			}
		}
		if err := sleepCtx(ctx, 25*time.Millisecond); err != nil {
			return err
		}
	}
	return errors.New("VM did not reach running state")
}

// TypeText types text as real keyboard events (reaches WT/conhost on the
// desktop), gap apart.
func TypeText(ctx context.Context, c *Client, text string, gap time.Duration) error {
	for _, r := range text {
		codes, err := CharToKeys(r)
		if err != nil {
			return err
		}
		if _, err := c.Execute(ctx, "send-key", map[string]any{"keys": qcodes(codes)}); err != nil {
			return err
		}
		if err := sleepCtx(ctx, gap); err != nil {
			return err
		}
	}
	return nil
}

// SendChord sends a chord such as "ctrl-c", "alt-f4" or "ret".
func SendChord(ctx context.Context, c *Client, chord string) error {
	_, err := c.Execute(ctx, "send-key", map[string]any{"keys": qcodes(strings.Split(chord, "-"))})
	return err
}

func absScale(value, size int) int {
	return int(math.Round(float64(value) / float64(size) * 0x7fff))
}

// ClickAt left-clicks at screen pixel (x, y) with the usb-tablet (absolute
// pointer). QMP abs axes run 0..0x7fff across the current display size.
func ClickAt(ctx context.Context, c *Client, x, y, width, height int) error {
	if width <= 0 || height <= 0 {
		return fmt.Errorf("invalid display size %dx%d", width, height)
	}
	move := map[string]any{"events": []any{
		map[string]any{"type": "abs", "data": map[string]any{"axis": "x", "value": absScale(x, width)}},
		map[string]any{"type": "abs", "data": map[string]any{"axis": "y", "value": absScale(y, height)}},
	}}
	if _, err := c.Execute(ctx, "input-send-event", move); err != nil {
		return err
	}
	for _, down := range []bool{true, false} {
		button := map[string]any{"events": []any{
			map[string]any{"type": "btn", "data": map[string]any{"button": "left", "down": down}},
		}}
		if _, err := c.Execute(ctx, "input-send-event", button); err != nil {
			return err
		}
		if err := sleepCtx(ctx, 40*time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

// Screendump writes the current display as PNG to an absolute host path.
func Screendump(ctx context.Context, c *Client, path string) error {
	_, err := c.Execute(ctx, "screendump", map[string]any{"filename": path, "format": "png"})
	return err
}
