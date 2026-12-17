package network

import (
	"net"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// takePort listens on a port the OS picks, on every interface like the
// validators do, and returns it. The port stays taken until the test ends.
func takePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "0.0.0.0:0") //nolint:gosec // the validators listen on every interface, so the port must be taken there too
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	return strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
}

// usePorts replaces pickPorts for the test. Attempt i (from 0) gets the ports
// of freePorts passed through pick(i, ports).
func usePorts(t *testing.T, pick func(attempt int, ports []string) []string) *int {
	t.Helper()
	attempts := 0
	pickPorts = func(n int) ([]string, error) {
		ports, err := freePorts(n)
		if err != nil {
			return nil, err
		}
		ports = pick(attempts, ports)
		attempts++
		return ports, nil
	}
	t.Cleanup(func() { pickPorts = freePorts })
	return &attempts
}

func TestNewRetriesTakenPort(t *testing.T) {
	// freePorts order: API, RPC and gRPC of validator 0, then the proxy and
	// P2P port of every validator. A taken RPC or P2P port fails the CometBFT
	// node start; a taken API or gRPC port fails that server's goroutine, which New
	// sees once LatestHeight returns, at least a second after the start.
	testCases := map[string]int{
		"api":  0,
		"rpc":  1,
		"grpc": 2,
		"p2p":  4,
	}

	for name, slot := range testCases {
		t.Run(name, func(t *testing.T) {
			taken := takePort(t)
			attempts := usePorts(t, func(attempt int, ports []string) []string {
				if attempt == 0 {
					ports[slot] = taken
				}
				return ports
			})

			cfg, err := DefaultConfigWithAppConfig(MinimumAppConfig())
			require.NoError(t, err)
			cfg.NumValidators = 1

			n, err := New(t, t.TempDir(), cfg)
			require.NoError(t, err)
			defer n.Cleanup()

			require.Equal(t, 2, *attempts)
			val := n.Validators[0]
			for _, addr := range []string{val.APIAddress, val.RPCAddress, val.AppConfig.GRPC.Address, val.P2PAddress} {
				require.NotContains(t, addr, ":"+taken)
			}

			_, err = n.WaitForHeight(2)
			require.NoError(t, err)
		})
	}
}

func TestNewReleasesLockWhenPortsStayTaken(t *testing.T) {
	taken := takePort(t)
	attempts := usePorts(t, func(_ int, ports []string) []string {
		for i := range ports {
			ports[i] = taken
		}
		return ports
	})

	cfg, err := DefaultConfigWithAppConfig(MinimumAppConfig())
	require.NoError(t, err)
	cfg.NumValidators = 1

	_, err = New(t, t.TempDir(), cfg)
	require.Error(t, err)
	require.True(t, isAddrInUse(err), err)
	require.Equal(t, maxStartAttempts, *attempts)

	// A failed New must release the lock and stop what it started, or the
	// next New in the process blocks forever.
	pickPorts = freePorts
	cfg, err = DefaultConfigWithAppConfig(MinimumAppConfig())
	require.NoError(t, err)
	cfg.NumValidators = 1

	n, err := New(t, t.TempDir(), cfg)
	require.NoError(t, err)
	n.Cleanup()
}
