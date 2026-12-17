#ifndef KOTO_CLIPBOARD_DARWIN_H
#define KOTO_CLIPBOARD_DARWIN_H

#import <Cocoa/Cocoa.h>

// koto_copy_via_pasteboard runs send_copy, which asks another app to copy its
// selection to pb, and returns the text that app copied, or nil. What pb held
// before is put back. If pb can't be backed up in full, or an earlier call is
// still waiting for a slow app, send_copy does not run and pb stays untouched.
NSString *koto_copy_via_pasteboard(NSPasteboard *pb, void (^send_copy)(void));

#endif
