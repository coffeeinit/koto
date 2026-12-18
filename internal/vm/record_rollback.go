package vm

import (
	"encoding/json"

	"github.com/coffeeinit/koto/internal/errs"
)

// cloneVM deep-copies a VM record through its JSON form (the on-disk
// contract), so slices, maps and nested config pointers are not shared
// with the original. Config commands clone before mutating and hand the
// clone to recordBeforeAPI as the rollback target.
func cloneVM(v *KotoVM) (*KotoVM, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, errs.Fail(errs.ExitFailed, "clone vm %s record: %v", v.Name, err)
	}
	var out KotoVM
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, errs.Fail(errs.ExitFailed, "clone vm %s record: %v", v.Name, err)
	}
	return &out, nil
}

// isLive reports whether the VM has a Firecracker API to talk to.
func isLive(v *KotoVM) bool { return v.State == "running" || v.State == "paused" }

// recordBeforeAPI is the record-before-API pattern for vm config commands:
// the mutated record is persisted first (so a restart re-applies exactly
// what was asked for), then the live Firecracker API call runs when live
// is true. If the API call fails, the record is rolled back to orig —
// both on disk and in memory — so the stored config never claims a change
// the running VM rejected. A rollback failure is reported together with
// the API error instead of masking it.
//
// orig is the pre-mutation clone from cloneVM. A nil orig means the
// command changed nothing in the record (e.g. a rate limit for a drive
// that is not in the record): the save is skipped and only the API call
// runs. A nil api, or live=false, means record-only (stopped VM).
func recordBeforeAPI(v, orig *KotoVM, live bool, api func() error) error {
	if orig != nil {
		if err := saveOrFail(v); err != nil {
			// The atomic-rename save left the old record on disk;
			// restore the in-memory copy to match it.
			*v = *orig
			return err
		}
	}
	if !live || api == nil {
		return nil
	}
	if err := api(); err != nil {
		if orig == nil {
			return err
		}
		if rbErr := Save(orig); rbErr != nil {
			return errs.Fail(errs.ExitFailed, "%v; rollback of vm %s record also failed: %v", err, v.Name, rbErr)
		}
		*v = *orig
		return err
	}
	return nil
}
