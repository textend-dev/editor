package app

// hasNestedSplit 判断是否有三个及以上标签。只有两个时，移出和解除的效果相同。
func (branch *split) hasNestedSplit() bool {
	return branch != nil && (branch.first.split != nil || branch.second.split != nil)
}

// detach 将指定标签移出分屏，保留其余标签的分屏和原焦点。
func (session *session) detach(item *tab) {
	if session.layout.detach(item) {
		session.notify()
	}
}

// unsplit 只解除目标标签所在的分屏。
func (session *session) unsplit(item *tab) {
	if session.layout.unsplit(item) {
		session.notify()
	}
}
