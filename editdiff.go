package main

import (
	"switchboard/repo"
)

func diffTotals(ds []repo.FileDiff) (added, deleted int) {
	for _, d := range ds {
		added += d.Added
		deleted += d.Deleted
	}
	return added, deleted
}
