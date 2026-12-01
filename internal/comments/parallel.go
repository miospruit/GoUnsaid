package comments

import (
	"sync"
	"sync/atomic"
)

const defaultWorkers = 8
const maxWorkers = 256

func parallel(count, workers int, job func(worker, index int)) {
	if workers == 1 || count <= 1 {
		for i := range count {
			job(0, i)
		}
		return
	}

	var next atomic.Int64
	var group sync.WaitGroup
	for worker := range min(count, workers) {
		group.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= count {
					return
				}
				job(worker, i)
			}
		})
	}
	group.Wait()
}
