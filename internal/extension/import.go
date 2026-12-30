package extension

import (
	"errors"

	"github.com/MoeForge/moejs"
)

// observePromise 在 Promise 所属的事件循环中接收结果。
func observePromise(runtime *moejs.Runtime, promise moejs.Value, done func(moejs.Value, error)) error {
	if _, _, ok := moejs.PromiseResult(promise); !ok {
		return errors.New("expected an asynchronous extension function")
	}
	then, err := runtime.Get(promise, "then")

	if err != nil {
		return err
	}
	resolve := runtime.Function("resolve", 1, func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		done(moejs.Arg(args, 0), nil)
		return moejs.Undefined(), nil
	})
	reject := runtime.Function("reject", 1, func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		done(moejs.Undefined(), &moejs.Exception{Value: moejs.Arg(args, 0)})
		return moejs.Undefined(), nil
	})
	_, err = runtime.CallFunction(then, promise, resolve, reject)
	return err
}
