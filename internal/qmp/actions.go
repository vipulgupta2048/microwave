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

// absEvents is the abs-axis pair that puts the usb-tablet at screen pixel
// (x, y). QMP abs axes run 0..0x7fff across the current display size.
func absEvents(x, y, width, height int) []any {
	return []any{
		map[string]any{"type": "abs", "data": map[string]any{"axis": "x", "value": absScale(x, width)}},
		map[string]any{"type": "abs", "data": map[string]any{"axis": "y", "value": absScale(y, height)}},
	}
}

// buttonEvent is one press or release of a QMP pointer button: left,
// middle, right, wheel-up or wheel-down.
func buttonEvent(button string, down bool) []any {
	return []any{map[string]any{"type": "btn", "data": map[string]any{"button": button, "down": down}}}
}

func sendEvents(ctx context.Context, c *Client, events []any) error {
	_, err := c.Execute(ctx, "input-send-event", map[string]any{"events": events})
	return err
}

func checkDisplay(width, height int) error {
	if width <= 0 || height <= 0 {
		return fmt.Errorf("invalid display size %dx%d", width, height)
	}
	return nil
}

// pressGap is the pause between a button going down and up, and between
// repeated clicks (inside Windows' double-click time).
const pressGap = 40 * time.Millisecond

// MoveTo moves the pointer to screen pixel (x, y) with the usb-tablet
// (absolute pointer).
func MoveTo(ctx context.Context, c *Client, x, y, width, height int) error {
	if err := checkDisplay(width, height); err != nil {
		return err
	}
	return sendEvents(ctx, c, absEvents(x, y, width, height))
}

// press holds button down, waits, and lets go.
func press(ctx context.Context, c *Client, button string) error {
	for _, down := range []bool{true, false} {
		if err := sendEvents(ctx, c, buttonEvent(button, down)); err != nil {
			return err
		}
		if err := sleepCtx(ctx, pressGap); err != nil {
			return err
		}
	}
	return nil
}

// ClickAt moves to screen pixel (x, y) and clicks button (left, middle or
// right) count times, quickly enough to be a double-click when count is 2.
func ClickAt(ctx context.Context, c *Client, x, y, width, height int, button string, count int) error {
	if err := MoveTo(ctx, c, x, y, width, height); err != nil {
		return err
	}
	for i := 0; i < count; i++ {
		if err := press(ctx, c, button); err != nil {
			return err
		}
	}
	return nil
}

// ScrollAt moves to screen pixel (x, y) and turns the wheel `amount` notches
// in direction "up" or "down".
func ScrollAt(ctx context.Context, c *Client, x, y, width, height int, direction string, amount int) error {
	if err := MoveTo(ctx, c, x, y, width, height); err != nil {
		return err
	}
	for i := 0; i < amount; i++ {
		if err := press(ctx, c, "wheel-"+direction); err != nil {
			return err
		}
	}
	return nil
}

// dragSteps is how many intermediate pointer positions a drag passes
// through: apps ignore a button that jumps across the screen in one event.
const dragSteps = 10

// DragFrom presses the left button at (x1, y1), moves to (x2, y2) in steps
// and releases there.
func DragFrom(ctx context.Context, c *Client, x1, y1, x2, y2, width, height int) error {
	if err := MoveTo(ctx, c, x1, y1, width, height); err != nil {
		return err
	}
	if err := sleepCtx(ctx, pressGap); err != nil {
		return err
	}
	if err := sendEvents(ctx, c, buttonEvent("left", true)); err != nil {
		return err
	}
	for step := 1; step <= dragSteps; step++ {
		x := x1 + (x2-x1)*step/dragSteps
		y := y1 + (y2-y1)*step/dragSteps
		if err := sleepCtx(ctx, pressGap); err != nil {
			return err
		}
		if err := MoveTo(ctx, c, x, y, width, height); err != nil {
			return err
		}
	}
	if err := sleepCtx(ctx, pressGap); err != nil {
		return err
	}
	return sendEvents(ctx, c, buttonEvent("left", false))
}

// Screendump writes the current display as PNG to an absolute host path.
func Screendump(ctx context.Context, c *Client, path string) error {
	_, err := c.Execute(ctx, "screendump", map[string]any{"filename": path, "format": "png"})
	return err
}
