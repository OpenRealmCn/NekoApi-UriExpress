package main

import (
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestRedisStartupAuthentication(t *testing.T) {
	const password = "cache-test-password"
	for _, tc := range []struct {
		name, required, supplied, want string
	}{
		{"no authentication", "", "", ""},
		{"authenticated", password, password, ""},
		{"missing password", password, "", "NOAUTH"},
		{"wrong password", password, "incorrect-test-password", "WRONGPASS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := miniredis.RunT(t)
			if tc.required != "" {
				server.RequireAuth(tc.required)
			}
			t.Setenv("REDIS_ADDR", server.Addr())
			t.Setenv("REDIS_USERNAME", "")
			t.Setenv("REDIS_PASSWORD", tc.supplied)
			t.Setenv("REDIS_DB", "0")
			t.Setenv("REDIS_TLS", "false")
			client := redis.NewClient(redisOptions())
			defer client.Close()
			err := checkRedis(t.Context(), client)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "REDIS_PASSWORD") {
				t.Fatalf("expected actionable %s diagnosis, got %v", tc.want, err)
			}
			if tc.supplied != "" && strings.Contains(err.Error(), tc.supplied) {
				t.Fatal("Redis credentials in error message")
			}
		})
	}
}
