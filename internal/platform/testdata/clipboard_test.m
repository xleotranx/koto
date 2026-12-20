// Exercises koto_copy_via_pasteboard on a private pasteboard, never the
// user's clipboard. Built and run by native_darwin_test.go.
#include "../clipboard_darwin.m"

static NSPasteboard *pb;
static int failures = 0;
static int copies = 0;

static void check(bool ok, const char *what) {
    if (ok) return;
    failures++;
    printf("FAIL: %s\n", what);
}

static void app_copies(void) {
    [pb clearContents];
    [pb setString:@"selected" forType:NSPasteboardTypeString];
}

static NSString *capture(double delay) {
    return koto_copy_via_pasteboard(pb, 0, ^{
        copies++;
        if (delay == 0) {
            app_copies();
            return;
        }
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(delay * NSEC_PER_SEC)),
                       dispatch_get_global_queue(0, 0), ^{ app_copies(); });
    });
}

static void hold_png(NSUInteger bytes) {
    [pb clearContents];
    [pb setData:[NSMutableData dataWithLength:bytes] forType:NSPasteboardTypePNG];
}

static void hold_text(NSString *text) {
    [pb clearContents];
    [pb setString:text forType:NSPasteboardTypeString];
}

static bool has_text(NSString *want) {
    return [[pb stringForType:NSPasteboardTypeString] isEqualToString:want];
}

int main(void) {
    @autoreleasepool {
        pb = [NSPasteboard pasteboardWithUniqueName];
        const NSUInteger mb = 1024 * 1024;

        hold_png(mb);
        check([capture(0) isEqualToString:@"selected"], "captures the selection");
        check([pb dataForType:NSPasteboardTypePNG].length == mb, "restores a small image");

        copies = 0;
        hold_png(3 * mb);
        check(capture(0) == nil && copies == 0, "does not copy over an image too large to back up");
        check([pb dataForType:NSPasteboardTypePNG].length == 3 * mb, "keeps a large image");

        copies = 0;
        NSMutableString *bigText = [NSMutableString stringWithCapacity:3 * mb];
        while (bigText.length < 3 * mb) {
            [bigText appendString:@"0123456789abcdef"];
        }
        hold_text(bigText);
        check(capture(0) == nil && copies == 0, "does not copy over text too large to back up");
        check([pb stringForType:NSPasteboardTypeString].length == bigText.length, "keeps large text");

        NSMutableArray *items = [NSMutableArray array];
        for (int i = 0; i < 3; i++) {
            NSPasteboardItem *item = [[NSPasteboardItem alloc] init];
            [item setData:[NSMutableData dataWithLength:mb * 3 / 2] forType:@"com.koto.test"];
            [items addObject:item];
        }
        [pb clearContents];
        [pb writeObjects:items];
        check(capture(0) == nil && copies == 0, "does not copy over items too large together");
        check(pb.pasteboardItems.count == 3, "keeps every item");

        [pb clearContents];
        check([capture(0) isEqualToString:@"selected"], "captures over an empty clipboard");
        check(pb.pasteboardItems.count == 0, "leaves an empty clipboard empty");

        hold_text(@"precious");
        copies = 0;
        check(capture(0.2) == nil, "gives up on a slow app");
        check(capture(0) == nil && copies == 1, "does not overlap a pending copy");
        usleep(400000);
        check(has_text(@"precious"), "restores the clipboard after a slow copy");
        check([capture(0) isEqualToString:@"selected"], "captures again after a slow copy");

        [pb releaseGlobally];
    }
    return failures != 0;
}
