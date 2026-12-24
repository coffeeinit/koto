package fc

import "github.com/coffeeinit/koto/internal/errs"

// ValidateTokenBucket checks one Firecracker token bucket. A bucket
// with size > 0 needs a positive refill_time (the refill rate is
// size/refill_time; Firecracker rejects refill_time 0). A zero-size
// bucket is the "no limit" spelling and must carry zero refill/burst
// so a half-written bucket is not silently dropped. Negative values
// are never valid (swagger minimum 0 on all three fields).
func ValidateTokenBucket(where string, b *TokenBucket) error {
	if b == nil {
		return nil
	}
	if b.Size < 0 || b.RefillTime < 0 || b.OneTimeBurst < 0 {
		return errs.Fail(errs.ExitUsage,
			"%s: token bucket size/refill_time/one_time_burst must be >= 0 (got size=%d refill_time=%d one_time_burst=%d)",
			where, b.Size, b.RefillTime, b.OneTimeBurst)
	}
	if b.Size == 0 && (b.RefillTime != 0 || b.OneTimeBurst != 0) {
		return errs.Fail(errs.ExitUsage,
			"%s: token bucket size is 0 but refill_time=%d one_time_burst=%d; give a positive size or omit the bucket",
			where, b.RefillTime, b.OneTimeBurst)
	}
	if b.Size > 0 && b.RefillTime == 0 {
		return errs.Fail(errs.ExitUsage,
			"%s: token bucket refill_time must be > 0 when size is %d", where, b.Size)
	}
	return nil
}

// ValidateRateLimiter checks a bandwidth/ops rate limiter. A present
// limiter with neither bucket is an empty object Firecracker would
// apply as nothing; reject it instead of silently dropping it.
func ValidateRateLimiter(where string, rl *RateLimiter) error {
	if rl == nil {
		return nil
	}
	if rl.Bandwidth == nil && rl.Ops == nil {
		return errs.Fail(errs.ExitUsage,
			"%s: rate_limiter has neither bandwidth nor ops bucket; give a bucket or omit rate_limiter", where)
	}
	if err := ValidateTokenBucket(where+".bandwidth", rl.Bandwidth); err != nil {
		return err
	}
	return ValidateTokenBucket(where+".ops", rl.Ops)
}
