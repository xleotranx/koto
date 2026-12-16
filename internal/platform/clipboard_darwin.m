//go:build darwin && cgo

#import <Carbon/Carbon.h>

#include "clipboard_darwin.h"

#include <stdatomic.h>
#include <unistd.h>

static const NSUInteger kMaxSingleRepBytes = 2u * 1024u * 1024u;
static const NSUInteger kMaxTotalBackupBytes = 4u * 1024u * 1024u;
static const useconds_t kLatePollUs = 10000;
static const int kLatePolls = 100; // 1 s

// Set from the backup until pb is restored, so two copies never overlap.
static atomic_flag g_copying = ATOMIC_FLAG_INIT;

static bool is_text_type(NSPasteboardType type) {
    return [type isEqualToString:NSPasteboardTypeString] ||
           [type isEqualToString:NSPasteboardTypeRTF] ||
           [type isEqualToString:NSPasteboardTypeHTML] ||
           [type isEqualToString:NSPasteboardTypeURL];
}

// backup returns a full copy of pb's items, or nil if any part is unreadable
// or too large to keep.
static NSArray<NSPasteboardItem *> *backup(NSPasteboard *pb) {
    NSMutableArray<NSPasteboardItem *> *saved = [NSMutableArray array];
    NSUInteger total = 0;
    for (NSPasteboardItem *item in pb.pasteboardItems) {
        NSPasteboardItem *copy = [[NSPasteboardItem alloc] init];
        for (NSPasteboardType type in item.types) {
            NSData *data = [item dataForType:type];
            if (!data) return nil;
            if (!is_text_type(type) &&
                (data.length > kMaxSingleRepBytes || total + data.length > kMaxTotalBackupBytes)) {
                return nil;
            }
            total += data.length;
            if (![copy setData:data forType:type]) return nil;
        }
        if (copy.types.count > 0) [saved addObject:copy];
    }
    return saved;
}

static void restore(NSPasteboard *pb, NSArray<NSPasteboardItem *> *saved) {
    [pb clearContents];
    if (saved.count > 0) [pb writeObjects:saved];
}

static bool user_is_copying(void) {
    return CGEventSourceKeyState(kCGEventSourceStateHIDSystemState, kVK_ANSI_C) ||
           CGEventSourceKeyState(kCGEventSourceStateHIDSystemState, kVK_ANSI_X);
}

NSString *koto_copy_via_pasteboard(NSPasteboard *pb, void (^send_copy)(void)) {
    if (atomic_flag_test_and_set(&g_copying)) return nil;
    NSInteger before = pb.changeCount;
    NSArray<NSPasteboardItem *> *saved = backup(pb);
    // A change during the backup means it may mix old and new contents.
    if (!saved || pb.changeCount != before) {
        atomic_flag_clear(&g_copying);
        return nil;
    }
    send_copy();

    static const useconds_t k_poll_us[] = {
        1000, 1000, 2000, 3000, 4000, 5000, 8000, 10000, 12000, 14000
    };
    for (size_t i = 0; i < sizeof k_poll_us / sizeof k_poll_us[0]; i++) {
        usleep(k_poll_us[i]);
        if (pb.changeCount != before) {
            NSString *text = [pb stringForType:NSPasteboardTypeString];
            restore(pb, saved);
            atomic_flag_clear(&g_copying);
            return text;
        }
    }

    // A slow app may still answer. Its text comes too late to use, but the
    // user's clipboard must come back, unless the user is the one copying.
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_UTILITY, 0), ^{
        @autoreleasepool {
            for (int i = 0; i < kLatePolls; i++) {
                usleep(kLatePollUs);
                if (pb.changeCount == before) continue;
                if (!user_is_copying()) restore(pb, saved);
                break;
            }
            atomic_flag_clear(&g_copying);
        }
    });
    return nil;
}
