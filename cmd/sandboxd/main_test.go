package main

import (
	"strings"
	"testing"
)

// TestServeRefusesBoundsThatLeaveACompanyNoRoom holds serve to bounds under
// which every company can read its answers, and no stalled stream or command
// outlives an operation: each refused before the service starts, naming its
// flag.
//
// Mutation: drop the per-company bound's check, and a company may be given
// the whole of --max-answer-bytes.
func TestServeRefusesBoundsThatLeaveACompanyNoRoom(t *testing.T) {
	base := []string{"--namespace=crewlet-sandboxd", "--agent-image=registry.example.com/sandboxd:v1"}
	for _, tc := range []struct {
		args []string
		flag string
	}{
		{args: []string{"--max-answer-bytes=4194304"}, flag: "--max-answer-bytes"},
		{args: []string{"--max-answer-bytes-per-company=1024"}, flag: "--max-answer-bytes-per-company"},
		{args: []string{"--max-answer-bytes=33554432", "--max-answer-bytes-per-company=33554432"},
			flag: "--max-answer-bytes-per-company"},
		{args: []string{"--stream-timeout=0s"}, flag: "--stream-timeout"},
		{args: []string{"--operation-timeout=1m", "--stream-timeout=1m"}, flag: "--operation-timeout"},
		{args: []string{"--max-exec-timeout=-1s"}, flag: "--max-exec-timeout"},
		{args: []string{"--max-exec-timeout=30m"}, flag: "--max-exec-timeout"},
		{args: []string{"--operation-timeout=10m", "--max-exec-timeout=9m1s"}, flag: "--max-exec-timeout"},
	} {
		err := serve(append(append([]string{}, base...), tc.args...))
		if err == nil || !strings.HasPrefix(err.Error(), tc.flag+" ") {
			t.Errorf("serve %v answered %v, want %s refused", tc.args, err, tc.flag)
		}
	}
}
