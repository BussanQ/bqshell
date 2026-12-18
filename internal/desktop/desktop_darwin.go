//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -x objective-c -fobjc-arc -mmacosx-version-min=13.0
#cgo LDFLAGS: -framework Cocoa -framework WebKit -framework Security -mmacosx-version-min=13.0
#include <stdlib.h>
void bqRun(void);
void bqEmit(const void *, size_t);
void bqAlert(const char *);
char *bqNative(const char *,const char *);
int bqVault(const char *,const char *,const char *,char **);
*/
import "C"

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"unsafe"
)

type Handler func(string, json.RawMessage) (any, error)

var source fs.FS
var handler Handler

func Run(assets fs.FS, call Handler) {
	source = assets
	handler = call
	C.bqRun()
}

func ctext(s string) (*C.char, func()) {
	v := C.CString(s)
	return v, func() { C.free(unsafe.Pointer(v)) }
}

func Alert(s string) {
	v, free := ctext(s)
	defer free()
	C.bqAlert(v)
}

//export bqAsset
func bqAsset(name *C.char, size *C.int) unsafe.Pointer {
	path := C.GoString(name)
	if !fs.ValidPath(path) {
		return nil
	}
	data, err := fs.ReadFile(source, path)
	if err != nil {
		return nil
	}
	*size = C.int(len(data))
	return C.CBytes(data)
}

func emit(payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	// bqEmit copies into an NSString before returning to Go.
	C.bqEmit(unsafe.Pointer(unsafe.SliceData(data)), C.size_t(len(data)))
}

func Send(event string, data any) { emit(map[string]any{"event": event, "data": data}) }

func native(method string, body json.RawMessage) (any, error) {
	name, f1 := ctext(method)
	defer f1()
	args, f2 := ctext(string(body))
	defer f2()
	ret := C.bqNative(name, args)
	if ret == nil {
		return nil, errors.New("系统操作失败")
	}
	defer C.free(unsafe.Pointer(ret))
	var res struct {
		Value json.RawMessage `json:"value"`
		Error string          `json:"error"`
	}
	if err := json.Unmarshal([]byte(C.GoString(ret)), &res); err != nil {
		return nil, err
	}
	if res.Error != "" {
		return nil, errors.New(res.Error)
	}
	return res.Value, nil
}

//export bqRequest
func bqRequest(message *C.char) {
	line := C.GoString(message)
	go func() {
		var m struct {
			ID     int64           `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			return
		}
		defer func() {
			if recover() != nil {
				emit(map[string]any{"id": m.ID, "error": "操作异常，请重试"})
			}
		}()
		var result any
		var err error
		if strings.HasPrefix(m.Method, "native.") {
			result, err = native(m.Method, m.Params)
		} else {
			result, err = handler(m.Method, m.Params)
		}
		if err != nil {
			emit(map[string]any{"id": m.ID, "error": err.Error()})
			return
		}
		emit(map[string]any{"id": m.ID, "result": result})
	}()
}

type Keychain struct{}

func vault(op, key, value string) (string, error) {
	if strings.ContainsRune(value, 0) {
		return "", errors.New("钥匙串不支持空字符")
	}
	a, f1 := ctext(op)
	defer f1()
	k, f2 := ctext(key)
	defer f2()
	v, f3 := ctext(value)
	defer f3()
	var out *C.char
	code := C.bqVault(a, k, v, &out)
	if code != 0 {
		if code == -25300 {
			return "", nil
		}
		return "", fmt.Errorf("macOS 钥匙串访问失败 (%d)", code)
	}
	if out == nil {
		return "", nil
	}
	defer C.free(unsafe.Pointer(out))
	return C.GoString(out), nil
}

func (Keychain) Get(key string) (string, error) { return vault("get", key, "") }
func (Keychain) Put(key, secret string) error   { _, err := vault("put", key, secret); return err }
func (Keychain) Delete(key string) error        { _, err := vault("delete", key, ""); return err }
