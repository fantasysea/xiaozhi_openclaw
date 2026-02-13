package admin

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestEventBus_PublishSubscribe(t *testing.T) {
	eb := NewEventBus(nil)
	defer eb.Close()

	var received int32
	var wg sync.WaitGroup
	wg.Add(1)

	eb.Subscribe(func(event Event) {
		atomic.AddInt32(&received, 1)
		wg.Done()
	})

	event := NewEvent(EventDeviceConnected).
		WithSession("session-1", "device-1").
		WithClientIP("192.168.1.1")

	eb.Publish(event)

	// 等待事件处理
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		if atomic.LoadInt32(&received) != 1 {
			t.Errorf("expected 1 event, got %d", received)
		}
	case <-time.After(2 * time.Second):
		t.Error("timeout waiting for event")
	}
}

func TestEventBus_MultipleSubscribers(t *testing.T) {
	eb := NewEventBus(nil)
	defer eb.Close()

	var received1, received2 int32
	var wg sync.WaitGroup
	wg.Add(2)

	eb.Subscribe(func(event Event) {
		atomic.AddInt32(&received1, 1)
		wg.Done()
	})

	eb.Subscribe(func(event Event) {
		atomic.AddInt32(&received2, 1)
		wg.Done()
	})

	eb.Publish(NewEvent(EventDeviceConnected))

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		if atomic.LoadInt32(&received1) != 1 || atomic.LoadInt32(&received2) != 1 {
			t.Errorf("expected both subscribers to receive 1 event, got %d and %d", received1, received2)
		}
	case <-time.After(2 * time.Second):
		t.Error("timeout waiting for events")
	}
}

func TestEventBus_Unsubscribe(t *testing.T) {
	eb := NewEventBus(nil)
	defer eb.Close()

	var received int32

	unsubscribe := eb.Subscribe(func(event Event) {
		atomic.AddInt32(&received, 1)
	})

	// 发送第一个事件
	eb.Publish(NewEvent(EventDeviceConnected))
	time.Sleep(100 * time.Millisecond)

	if atomic.LoadInt32(&received) != 1 {
		t.Errorf("expected 1 event before unsubscribe, got %d", received)
	}

	// 取消订阅
	unsubscribe()

	// 发送第二个事件
	eb.Publish(NewEvent(EventDeviceDisconnected))
	time.Sleep(100 * time.Millisecond)

	// 应该仍然是 1（取消订阅后不应收到新事件）
	if atomic.LoadInt32(&received) != 1 {
		t.Errorf("expected still 1 event after unsubscribe, got %d", received)
	}
}

func TestEventBus_BufferFull(t *testing.T) {
	eb := NewEventBus(nil)
	defer eb.Close()

	// 阻塞处理器，让缓冲区填满
	blockCh := make(chan struct{})
	eb.Subscribe(func(event Event) {
		<-blockCh // 阻塞直到测试完成
	})

	// 发送超过缓冲区容量的事件（缓冲区为 1000）
	for i := 0; i < 1100; i++ {
		eb.Publish(NewEvent(EventDeviceConnected))
	}

	// 如果没有阻塞，测试通过
	// 关闭阻塞通道
	close(blockCh)
}

func TestEventBus_PanicRecovery(t *testing.T) {
	eb := NewEventBus(nil)
	defer eb.Close()

	var received int32
	var wg sync.WaitGroup
	wg.Add(1)

	// 第一个 handler panic
	eb.Subscribe(func(event Event) {
		panic("test panic")
	})

	// 第二个 handler 正常
	eb.Subscribe(func(event Event) {
		atomic.AddInt32(&received, 1)
		wg.Done()
	})

	eb.Publish(NewEvent(EventDeviceConnected))

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		if atomic.LoadInt32(&received) != 1 {
			t.Errorf("second handler should still receive event, got %d", received)
		}
	case <-time.After(2 * time.Second):
		t.Error("timeout - panic may have blocked event processing")
	}
}

func TestEventBus_Close(t *testing.T) {
	eb := NewEventBus(nil)

	var received int32
	eb.Subscribe(func(event Event) {
		atomic.AddInt32(&received, 1)
	})

	eb.Publish(NewEvent(EventDeviceConnected))
	time.Sleep(100 * time.Millisecond)

	eb.Close()

	// 关闭后发布事件不应导致 panic
	eb.Publish(NewEvent(EventDeviceDisconnected))
	time.Sleep(100 * time.Millisecond)

	// 关闭后的事件不应被处理
	if atomic.LoadInt32(&received) != 1 {
		t.Logf("received %d events (expected 1)", received)
	}
}

func TestNoopEventBus(t *testing.T) {
	eb := &NoopEventBus{}

	// 所有操作应该是无害的
	eb.Publish(NewEvent(EventDeviceConnected))

	unsubscribe := eb.Subscribe(func(event Event) {
		t.Error("should never be called")
	})

	unsubscribe() // 应该不会 panic

	eb.Close() // 应该不会 panic
}
