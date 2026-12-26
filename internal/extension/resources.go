package extension

import (
	"maps"
	"os"
	"testing/fstest"
)

// resources 保存启动所需的注册信息和当前实例的资源快照。
type resources struct {
	localePaths map[string]string
	files       fstest.MapFS
}

// sameIndex 只比较首屏恢复所需的记录。
func (snapshot *resources) sameIndex(next *resources) bool {
	if snapshot == nil {
		snapshot = &resources{}
	}
	if next == nil {
		next = &resources{}
	}
	return maps.Equal(snapshot.localePaths, next.localePaths)
}

// hooks 入口执行期间暂存全部注册，失败时一起丢弃。
func (loader *Loader) hooks(root *os.Root, pending *resources) registrations {
	return registrations{
		locale: func(tag, name string) error {
			return loader.registerLocale(root, pending, tag, name)
		},
	}
}
