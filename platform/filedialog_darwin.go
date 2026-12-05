package platform

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>
#include <stdint.h>
#include <stdlib.h>

extern void fileDialogDone(uintptr_t id, char *path);

static void runFileDialog(uintptr_t id, int save, const char *title, const char *name) {
	NSString *t = [[NSString alloc] initWithUTF8String:title];
	NSString *n = [[NSString alloc] initWithUTF8String:name];
	dispatch_async(dispatch_get_main_queue(), ^{
		@autoreleasepool {
			NSSavePanel *p;
			if (save) {
				p = [NSSavePanel savePanel];
				[p setNameFieldStringValue:n];
			} else {
				NSOpenPanel *o = [NSOpenPanel openPanel];
				[o setCanChooseFiles:YES];
				[o setCanChooseDirectories:NO];
				[o setAllowsMultipleSelection:NO];
				p = o;
			}
			[p setMessage:t];
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
			[p setAllowedFileTypes:@[@"json"]];
#pragma clang diagnostic pop
			[t release];
			[n release];
			[NSApp activateIgnoringOtherApps:YES];
			char *path = NULL;
			if ([p runModal] == NSModalResponseOK) {
				path = (char *)[[[p URL] path] UTF8String];
			}
			fileDialogDone(id, path);
		}
	});
}
*/
import "C"

import (
	"sync"
	"unsafe"
)

const HasFileDialog = true

var (
	dialogMu   sync.Mutex
	dialogNext uintptr
	dialogs    = map[uintptr]chan string{}
)

func fileDialog(save bool, title, name string) (string, error) {
	ch := make(chan string, 1)
	dialogMu.Lock()
	dialogNext++
	id := dialogNext
	dialogs[id] = ch
	dialogMu.Unlock()
	t, n := C.CString(title), C.CString(name)
	defer C.free(unsafe.Pointer(t))
	defer C.free(unsafe.Pointer(n))
	s := C.int(0)
	if save {
		s = 1
	}
	C.runFileDialog(C.uintptr_t(id), s, t, n)
	return <-ch, nil
}

func ChooseFile(title string) (string, error) { return fileDialog(false, title, "") }

func ChooseSaveFile(title, name string) (string, error) { return fileDialog(true, title, name) }
