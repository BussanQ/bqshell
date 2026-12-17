//go:build !darwin

package monitor

import "context"

func (m *Monitor) sampleLocal(ctx context.Context, s *sample) error {
	return m.sampleLinux(ctx, s)
}

func (m *Monitor) signalLocal(ctx context.Context, pid int, signal, birth string) error {
	return m.signalLinux(ctx, pid, signal, birth)
}
