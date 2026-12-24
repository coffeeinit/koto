package fc

import "testing"

func TestValidateRateLimiter(t *testing.T) {
	ok := []*RateLimiter{
		nil,
		{Bandwidth: &TokenBucket{Size: 1024, RefillTime: 1000, OneTimeBurst: 512}},
		{Ops: &TokenBucket{Size: 10, RefillTime: 1000}},
		{Bandwidth: &TokenBucket{}}, // zero bucket = no limit spelling
	}
	for i, rl := range ok {
		if err := ValidateRateLimiter("x", rl); err != nil {
			t.Errorf("ok[%d] rejected: %v", i, err)
		}
	}
	bad := []*RateLimiter{
		{},
		{Bandwidth: &TokenBucket{Size: -1, RefillTime: 1000}},
		{Bandwidth: &TokenBucket{Size: 1024, RefillTime: -1000}},
		{Bandwidth: &TokenBucket{Size: 1024, RefillTime: 1000, OneTimeBurst: -1}},
		{Bandwidth: &TokenBucket{Size: 1024}},          // refill 0
		{Bandwidth: &TokenBucket{RefillTime: 1000}},    // size 0 with refill
		{Ops: &TokenBucket{Size: 0, OneTimeBurst: 10}}, // size 0 with burst
		{Bandwidth: &TokenBucket{Size: 1, RefillTime: 1}, Ops: &TokenBucket{Size: -1, RefillTime: 1}},
	}
	for i, rl := range bad {
		if err := ValidateRateLimiter("x", rl); err == nil {
			t.Errorf("bad[%d] accepted: %+v", i, rl)
		}
	}
}
