package app

// fileQueue 按请求顺序交付读写结果。只有主线程增删任务、更新文档或显示提示。
type fileQueue struct {
	dispatch   func(func())
	result     <-chan func() error
	pending    []func() error
	applyDepth int
}

// hasWork 只统计仍可等待的读写和排队任务。回调内关闭标签时不能等待回调自身。
func (queue *fileQueue) hasWork() bool { return queue.result != nil || len(queue.pending) != 0 }

// submit 交付结果期间收到的新请求必须排队，当前保存可能还要继续写盘。
func (queue *fileQueue) submit(start func() error) error {
	if queue.applyDepth == 0 && !queue.hasWork() {
		return start()
	}
	queue.pending = append(queue.pending, start)
	return nil
}

// run 后台只处理快照。没有原生事件循环时，调用线程直接接收结果。
func (queue *fileQueue) run(work func() func() error) error {
	dispatch := queue.dispatch

	if dispatch == nil {
		return work()()
	}
	result := make(chan func() error, 1)
	queue.result = result
	go func() {
		result <- work()
		// 先交付结果再唤醒主线程。退出时可以直接取结果，不等待 RunOnMain 返回。
		dispatch(func() {
			if queue.result == result {
				queue.complete()
			}
		})
	}()
	return nil
}

// complete 先交付当前结果，再依次启动等待的请求。回调可用 run 继续同一次保存。
func (queue *fileQueue) complete() {
	if queue.result != nil {
		apply := <-queue.result
		queue.result = nil
		// MyGo 等待监听或对话框时会处理原生事件，关闭操作可能嵌套交付下一份结果。
		queue.applyDepth++
		_ = apply()
		queue.applyDepth--
	}

	for queue.result == nil && len(queue.pending) > 0 {
		start := queue.pending[0]
		queue.pending[0] = nil
		queue.pending = queue.pending[1:]
		_ = start()
	}
}

// flush 关闭或退出时，即使正在交付上一项结果，也要等排队的读写全部完成。
func (queue *fileQueue) flush() {
	for queue.hasWork() {
		queue.complete()
	}
}
