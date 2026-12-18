package javapack

import "runtime"

// Workers is how many goroutines a conversion uses for its parallel steps (pictures, entities,
// form icons, packing the zip). 0: half the CPUs Go may use, at least 1. A server that shares
// its machine sets it lower; the output is the same for every value.
var Workers int

func (b *builder) workers() int {
	if Workers > 0 {
		return Workers
	}
	return max(1, runtime.GOMAXPROCS(0)/2)
}

// ordered runs work(0) .. work(n-1) on the workers and use(i, result) on this goroutine in
// order, at most a few results ahead of use (so the results never all sit in memory). A panic
// in work is raised again here, as if work had run on this goroutine.
func ordered[T any](b *builder, n int, work func(i int) T, use func(i int, v T)) {
	type result struct {
		v     T
		panic any
	}
	workers := b.workers()
	results := make([]chan result, n)
	for i := range results {
		results[i] = make(chan result, 1)
	}
	ahead := make(chan struct{}, 2*workers)
	jobs := make(chan int)
	go func() {
		for i := range n {
			ahead <- struct{}{}
			jobs <- i
		}
		close(jobs)
	}()
	run := func(i int) (r result) {
		defer func() {
			if p := recover(); p != nil {
				r.panic = p
			}
		}()
		return result{v: work(i)}
	}
	for range workers {
		go func() {
			for i := range jobs {
				results[i] <- run(i)
			}
		}()
	}
	for i := range n {
		r := <-results[i]
		<-ahead
		if r.panic != nil {
			go func() { // let the feeder and the workers finish
				for j := i + 1; j < n; j++ {
					<-results[j]
					<-ahead
				}
			}()
			panic(r.panic)
		}
		use(i, r.v)
	}
}
