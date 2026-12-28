package bootstrap

import (
	"context"
	"errors"
	"net"
	"syscall"
	"testing"
	"time"
)

func TestMySQLStartup(t *testing.T) {
	denied := errors.New("access denied")

	for _, tt := range []struct {
		name  string
		first error
		calls int
		want  error
	}{
		{"ready", nil, 1, nil},
		{"refused", &net.OpError{
			Op:  "dial",
			Err: syscall.ECONNREFUSED,
		}, 2, nil},
		{"dns", &net.DNSError{IsNotFound: true}, 2, nil},
		{"denied", denied, 1, denied},
	} {
		t.Run(tt.name, func(t *testing.T) {
			n := 0

			err := waitMySQL(context.Background(), func(context.Context) error {
				n++
				if n == 1 {
					return tt.first
				}
				return nil
			}, time.Millisecond)

			if n != tt.calls || err != tt.want {
				t.Fatalf("calls=%d err=%v", n, err)
			}
		})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	err := waitMySQL(ctx, func(context.Context) error {
		return syscall.ECONNREFUSED
	}, time.Hour)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}
