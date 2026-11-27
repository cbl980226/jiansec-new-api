package astrlinkguard_test

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/pkg/astrlinkguard"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Set ASTRLINK_GUARD_HOME to the same directory layout as the shipped image
// to exercise its actual CPU model without making the Go suite fetch weights.
func TestPackagedGuard(t *testing.T) {
	if os.Getenv("ASTRLINK_GUARD_HOME") == "" {
		t.Skip("packaged worker and model required")
	}
	text := "🚀请联系张伟，电话 13812345678，邮箱 zhangwei@example.com，收货地址：北京市海淀区中关村大街 27 号。"
	spans, err := astrlinkguard.Detect(context.Background(), []string{"Hello world", text})
	require.NoError(t, err)
	values := map[string]string{}
	for _, span := range spans {
		require.Equal(t, 1, span.TextID)
		values[span.Label] = text[span.Start:span.End]
		assert.GreaterOrEqual(t, span.Score, 0.8)
	}
	assert.Equal(t, "张伟", values["private_person"])
	assert.Equal(t, "13812345678", values["phone"])
	assert.Equal(t, "zhangwei@example.com", values["email"])
	assert.Contains(t, values["private_address"], "中关村大街")
}

// The child bridges worker stdio to the test so the parent can decide exactly
// when inference completes and observe when the OS reaps the worker.
func TestWorkerPipeFixture(t *testing.T) {
	address := os.Getenv("GUARD_TEST_PIPE")
	if address == "" {
		return
	}
	conn, err := net.Dial("tcp4", address)
	require.NoError(t, err)
	_, err = fmt.Fprintln(conn, os.Getpid())
	require.NoError(t, err)
	go func() { _, _ = io.Copy(os.Stdout, conn) }()
	_, _ = io.Copy(conn, os.Stdin)
	os.Exit(0)
}

func TestWorkerCancellationAndPolicyRelease(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires Linux process and executable layout")
	}
	home := t.TempDir()
	exe, err := os.Executable()
	require.NoError(t, err)
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	t.Setenv("GUARD_TEST_PIPE", listener.Addr().String())
	t.Setenv("GUARD_TEST_BINARY", exe)
	t.Setenv("ASTRLINK_GUARD_HOME", home)
	require.NoError(t, os.WriteFile(filepath.Join(home, "astrlink-privacy-worker"), []byte("#!/bin/sh\nexec \"$GUARD_TEST_BINARY\" -test.run '^TestWorkerPipeFixture$'\n"), 0700))
	policy := operation_setting.GetConversationAuditPolicy()
	t.Cleanup(func() { operation_setting.SetConversationAuditPolicy(policy) })
	// An unsaved dry run may infer even when the active policy uses regex.
	pid, conn, result := beginFixtureInference(t, listener, t.Context())
	writeFixtureFrame(t, conn, `{"version":1,"id":1,"spans":[]}`)
	require.NoError(t, <-result)
	require.NoDirExists(t, pid, "a draft must not keep the model resident")
	enabled := *policy
	enabled.DefaultMode = "audit"
	enabled.Detector = "local_model"
	enabled.AstrLinkGuard = &operation_setting.AstrLinkGuardConfig{Enabled: true, Categories: []string{"private_person"}}
	operation_setting.SetConversationAuditPolicy(&enabled)

	// Each fresh worker starts at request 1. A cancelled exchange must be
	// reaped before a later caller can receive the old response.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	pid, _, result = beginFixtureInference(t, listener, ctx)
	cancel()
	require.ErrorIs(t, <-result, context.Canceled)
	require.NoDirExists(t, pid)

	pid, conn, result = beginFixtureInference(t, listener, t.Context())
	writeFixtureFrame(t, conn, `{"version":1,"id":1,"spans":[]}`)
	require.NoError(t, <-result)
	require.DirExists(t, pid)
	require.NoError(t, operation_setting.LoadConversationAuditPolicy(`{"version":2,"default_mode":"off","categories":[],"replacement":"[REDACTED]","final_check":"reject","rules":[]}`))
	require.NoDirExists(t, pid)

	// A group exception can still request inference with the default off.
	scoped := enabled
	scoped.DefaultMode = "off"
	scoped.Exceptions = []operation_setting.ConversationAuditException{{Scope: "account_group", Value: "support", Mode: "audit"}}
	operation_setting.SetConversationAuditPolicy(&scoped)
	pid, conn, result = beginFixtureInference(t, listener, t.Context())
	writeFixtureFrame(t, conn, `{"version":1,"id":1,"spans":[]}`)
	require.NoError(t, <-result)
	require.DirExists(t, pid)
	allOff := scoped
	allOff.Exceptions = []operation_setting.ConversationAuditException{{Scope: "account_group", Value: "support", Mode: "off"}}
	operation_setting.SetConversationAuditPolicy(&allOff)
	require.NoDirExists(t, pid, "no effective audit policy can use this worker")

	// Clearing model categories lets an in-flight exchange finish.
	operation_setting.SetConversationAuditPolicy(&enabled)
	pid, conn, result = beginFixtureInference(t, listener, t.Context())
	empty := enabled
	empty.AstrLinkGuard = &operation_setting.AstrLinkGuardConfig{Enabled: true, Categories: []string{}}
	operation_setting.SetConversationAuditPolicy(&empty)
	require.DirExists(t, pid)
	writeFixtureFrame(t, conn, `{"version":1,"id":1,"spans":[]}`)
	require.NoError(t, <-result)
	require.NoDirExists(t, pid)

	// A request holding an older snapshot can still run its final check
	// after the settings change, but cannot leave the weights resident.
	pid, conn, result = beginFixtureInference(t, listener, t.Context())
	writeFixtureFrame(t, conn, `{"version":1,"id":1,"spans":[]}`)
	require.NoError(t, <-result)
	require.NoDirExists(t, pid)
}

func beginFixtureInference(t *testing.T, listener *net.TCPListener, ctx context.Context) (string, net.Conn, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	t.Cleanup(cancel)
	result := make(chan error, 1)
	go func() {
		_, err := astrlinkguard.Detect(ctx, []string{"请联系张伟。"})
		result <- err
	}()
	require.NoError(t, listener.SetDeadline(time.Now().Add(10*time.Second)))
	conn, err := listener.Accept()
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	require.NoError(t, conn.SetDeadline(time.Now().Add(10*time.Second)))
	reader := bufio.NewReader(conn)
	pid, err := reader.ReadString('\n')
	require.NoError(t, err)
	writeFixtureFrame(t, conn, `{"version":1,"ready":true}`)
	var length uint32
	require.NoError(t, binary.Read(reader, binary.BigEndian, &length))
	_, err = io.CopyN(io.Discard, reader, int64(length))
	require.NoError(t, err)
	return filepath.Join("/proc", strings.TrimSpace(pid)), conn, result
}

func writeFixtureFrame(t *testing.T, conn net.Conn, data string) {
	t.Helper()
	require.NoError(t, binary.Write(conn, binary.BigEndian, uint32(len(data))))
	_, err := io.WriteString(conn, data)
	require.NoError(t, err)
}
