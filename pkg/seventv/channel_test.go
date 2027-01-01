package seventv

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRemember(t *testing.T) {
	var calls int32
	fetch := func(key string) ([]Emote, error) {
		atomic.AddInt32(&calls, 1)
		time.Sleep(20 * time.Millisecond)
		if key == "bad" {
			return nil, errors.New("test")
		}
		return []Emote{{Name: key}}, nil
	}
	expect := func(want int32) {
		t.Helper()
		if n := atomic.SwapInt32(&calls, 0); n != want {
			t.Errorf("fetched %d times, want %d", n, want)
		}
	}

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if e, err := remember("a", fetch); err != nil || len(e) != 1 || e[0].Name != "a" {
				t.Errorf("got %v, %v", e, err)
			}
		}()
	}
	wg.Wait()
	expect(1)

	remember("b", fetch)
	expect(1)
	for i := 0; i < 2; i++ {
		if _, err := remember("bad", fetch); err == nil {
			t.Error("no error")
		}
	}
	expect(2)

	cache["a"].at = time.Now().Add(-2 * cacheTime)
	remember("a", fetch)
	expect(1)
}
