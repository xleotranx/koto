#ifndef KOTO_CLIPBOARD_DARWIN_H
#define KOTO_CLIPBOARD_DARWIN_H

#import <Cocoa/Cocoa.h>

// koto_copy_via_pasteboard runs send_copy, which asks another app to copy its
// selection to pb, and returns the text that app copied, or nil. What pb held
// before is put back. target_pid, when non-zero, is the app that should own a
// late copy; copies from another app are left alone.
NSString *koto_copy_via_pasteboard(NSPasteboard *pb, int target_pid, void (^send_copy)(void));

#endif
