//go:build darwin && cgo

#import <AppKit/AppKit.h>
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
            if (data.length > kMaxSingleRepBytes || total + data.length > kMaxTotalBackupBytes) {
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
    bool cmd = CGEventSourceKeyState(kCGEventSourceStateHIDSystemState, kVK_Command) ||
               CGEventSourceKeyState(kCGEventSourceStateHIDSystemState, kVK_RightCommand);
    if (!cmd) return false;
    return CGEventSourceKeyState(kCGEventSourceStateHIDSystemState, kVK_ANSI_C) ||
           CGEventSourceKeyState(kCGEventSourceStateHIDSystemState, kVK_ANSI_X);
}

static bool front_is_target(int target_pid) {
    if (target_pid <= 0) return true;
    NSRunningApplication *front = NSWorkspace.sharedWorkspace.frontmostApplication;
    return front != nil && front.processIdentifier == target_pid;
}

NSString *koto_copy_via_pasteboard(NSPasteboard *pb, int target_pid, void (^send_copy)(void)) {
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

    // A slow app may still answer. Restore only a copy from the target app,
    // and only if no second copy lands while we check.
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_UTILITY, 0), ^{
        @autoreleasepool {
            for (int i = 0; i < kLatePolls; i++) {
                usleep(kLatePollUs);
                if (pb.changeCount == before) continue;
                NSInteger seq = pb.changeCount;
                if (front_is_target(target_pid) && !user_is_copying()) {
                    usleep(20000);
                    if (pb.changeCount == seq && front_is_target(target_pid) && !user_is_copying()) {
                        restore(pb, saved);
                    }
                }
                break;
            }
            atomic_flag_clear(&g_copying);
        }
    });
    return nil;
}
