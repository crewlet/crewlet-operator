package enginetest

import (
	"net"
	"slices"
	"testing"
)

// TestReservedPortsNeverCoincide: no two ports one start reserves are the
// same, and none is still held once they are handed over, so the engine can
// bind every one. The kernel here hands out the lowest port nothing holds,
// as a real one may hand a closed listener's port out again: a reservation
// that closed a listener before drawing the next would draw that port twice.
func TestReservedPortsNeverCoincide(t *testing.T) {
	k := &reusingKernel{held: map[int]bool{}}
	got := reservePorts(t, 3, k.listen)
	if len(got) != 3 {
		t.Fatalf("reservePorts(3) = %v, want 3 ports", got)
	}
	sorted := slices.Sorted(slices.Values(got))
	if len(slices.Compact(sorted)) != len(got) {
		t.Errorf("reservePorts(3) = %v: two of the ports coincide", got)
	}
	if len(k.held) != 0 {
		t.Errorf("reservePorts(3) still holds %v once it returned, which the engine could not bind", k.held)
	}
}

// reusingKernel hands every listen the lowest port it holds no listener on.
type reusingKernel struct{ held map[int]bool }

func (k *reusingKernel) listen() (net.Listener, error) {
	port := 40000
	for k.held[port] {
		port++
	}
	k.held[port] = true
	return &heldPort{kernel: k, port: port}, nil
}

// heldPort is a listener of reusingKernel's; Close frees its port.
type heldPort struct {
	kernel *reusingKernel
	port   int
}

func (l *heldPort) Accept() (net.Conn, error) { return nil, net.ErrClosed }

func (l *heldPort) Close() error {
	delete(l.kernel.held, l.port)
	return nil
}

func (l *heldPort) Addr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: l.port} }
