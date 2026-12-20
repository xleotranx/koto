//go:build darwin && cgo

#import <Cocoa/Cocoa.h>
#import <ApplicationServices/ApplicationServices.h>
#import <Carbon/Carbon.h>

#include "bridge_darwin.h"
#include "clipboard_darwin.h"

#include <dlfcn.h>
#include <math.h>
#include <pthread.h>
#include <stdatomic.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

extern void kotoGoOnMouseSelect(int x, int y, bool upward, char *text, char *appName, char *bundleID, uint64_t targetID, bool writable);
extern void kotoGoOnClickOutside(void);

static bool g_hook_enabled = true;
static _Atomic bool g_overlay_visible = false;
static _Atomic uint64_t g_sel_gen = 0;
static id g_mouse_monitor = nil;

static pthread_mutex_t g_focus_lock = PTHREAD_MUTEX_INITIALIZER;
static AXUIElementRef g_sel_elem = NULL;
static CFRange g_sel_range;
static NSRange g_inner_range;
static uint64_t g_target_id = 0;
static NSString *g_original = nil;
static NSString *g_applied = nil;

static bool g_is_down = false;
static NSPoint g_down_pt;
static NSTimeInterval g_down_time = 0;
static NSPoint g_last_up_pt;
static NSTimeInterval g_last_up_time = 0;

static pthread_mutex_t g_ignored_lock = PTHREAD_MUTEX_INITIALIZER;
static NSSet<NSString *> *g_ignored_bundles = nil;

static dispatch_queue_t selection_queue(void) {
    static dispatch_queue_t q = NULL;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        q = dispatch_queue_create("io.github.xleotranx.koto.selection", DISPATCH_QUEUE_SERIAL);
    });
    return q;
}

static char *dup_ns(NSString *s) {
    if (!s || !s.length) return NULL;
    const char *u = s.UTF8String;
    return u ? strdup(u) : NULL;
}

static bool is_sensitive_bundle(NSString *bundleID) {
    if (!bundleID.length) return false;
    NSString *low = bundleID.lowercaseString;
    return [low containsString:@"1password"] ||
           [low containsString:@"bitwarden"] ||
           [low containsString:@"keychainaccess"] ||
           [low containsString:@"lastpass"] ||
           [low containsString:@"dashlane"] ||
           [low containsString:@"keepassxc"];
}

static bool is_ignored_bundle(NSString *bundleID) {
    if (!bundleID.length) return false;
    NSString *low = bundleID.lowercaseString;
    pthread_mutex_lock(&g_ignored_lock);
    bool ignored = g_ignored_bundles != nil && [g_ignored_bundles containsObject:low];
    pthread_mutex_unlock(&g_ignored_lock);
    return ignored;
}

void koto_set_ignored_bundles(const char *lines) {
    @autoreleasepool {
        NSMutableSet<NSString *> *next = [NSMutableSet set];
        if (lines && lines[0]) {
            NSString *raw = [NSString stringWithUTF8String:lines];
            for (NSString *part in [raw componentsSeparatedByString:@"\n"]) {
                NSString *trimmed = [[part stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]] lowercaseString];
                if (trimmed.length > 0) {
                    [next addObject:trimmed];
                }
            }
        }
        pthread_mutex_lock(&g_ignored_lock);
        g_ignored_bundles = next.count > 0 ? [next copy] : nil;
        pthread_mutex_unlock(&g_ignored_lock);
    }
}

static CGFloat main_screen_top(void) {
    NSScreen *screen = NSScreen.screens.firstObject;
    return screen ? screen.frame.size.height : 0;
}

static void cocoa_to_plat(NSPoint p, int *x, int *y) {
    *x = (int)lround(p.x);
    *y = (int)lround(main_screen_top() - p.y);
}

static bool is_own_window_at(NSPoint p) {
    NSInteger top = [NSWindow windowNumberAtPoint:p belowWindowWithWindowNumber:0];
    if (top <= 0) return false;
    NSWindow *w = [NSApp windowWithWindowNumber:top];
    return w != nil && w.isVisible;
}

static bool is_selectable_cocoa(NSPoint p) {
    if (is_own_window_at(p)) return false;
    for (NSScreen *screen in NSScreen.screens) {
        if (!NSPointInRect(p, screen.frame)) continue;
        return NSPointInRect(p, screen.visibleFrame);
    }
    return false;
}

static char *trim_utf8_dup(const char *s) {
    if (!s) return NULL;
    while (*s && ((unsigned char)*s == ' ' || *s == '\t' || *s == '\r' || *s == '\n')) s++;
    size_t len = strlen(s);
    while (len > 0 && ((unsigned char)s[len - 1] == ' ' || s[len - 1] == '\t' ||
                       s[len - 1] == '\r' || s[len - 1] == '\n')) {
        len--;
    }
    if (len == 0) return NULL;
    char *out = (char *)malloc(len + 1);
    if (!out) return NULL;
    memcpy(out, s, len);
    out[len] = '\0';
    return out;
}

static char *copy_selected_from_element(AXUIElementRef elem) {
    if (!elem) return NULL;
    CFTypeRef val = NULL;
    if (AXUIElementCopyAttributeValue(elem, kAXSelectedTextAttribute, &val) == kAXErrorSuccess && val) {
        char *out = NULL;
        if (CFGetTypeID(val) == CFStringGetTypeID()) {
            NSString *s = (__bridge NSString *)val;
            out = trim_utf8_dup(s.UTF8String);
        }
        CFRelease(val);
        if (out) return out;
    }

    CFTypeRef range_val = NULL;
    if (AXUIElementCopyAttributeValue(elem, kAXSelectedTextRangeAttribute, &range_val) == kAXErrorSuccess && range_val) {
        CFTypeRef ranged_str = NULL;
        if (AXUIElementCopyParameterizedAttributeValue(elem, kAXStringForRangeParameterizedAttribute, range_val, &ranged_str) == kAXErrorSuccess && ranged_str) {
            char *out = NULL;
            if (CFGetTypeID(ranged_str) == CFStringGetTypeID()) {
                NSString *s = (__bridge NSString *)ranged_str;
                out = trim_utf8_dup(s.UTF8String);
            }
            CFRelease(ranged_str);
            CFRelease(range_val);
            if (out) return out;
        } else {
            CFRelease(range_val);
        }
    }
    return NULL;
}

static bool ax_editable(AXUIElementRef elem) {
    CFTypeRef subrole = NULL;
    if (AXUIElementCopyAttributeValue(elem, kAXSubroleAttribute, &subrole) == kAXErrorSuccess && subrole) {
        bool secure = CFEqual(subrole, kAXSecureTextFieldSubrole);
        CFRelease(subrole);
        if (secure) return false;
    }
    Boolean text = false, range = false;
    return AXUIElementIsAttributeSettable(elem, kAXSelectedTextAttribute, &text) == kAXErrorSuccess &&
           text && AXUIElementIsAttributeSettable(elem, kAXSelectedTextRangeAttribute, &range) == kAXErrorSuccess && range;
}

static bool ax_range(AXUIElementRef elem, CFRange *out) {
    CFTypeRef value = NULL;
    if (AXUIElementCopyAttributeValue(elem, kAXSelectedTextRangeAttribute, &value) != kAXErrorSuccess || !value) return false;
    bool ok = CFGetTypeID(value) == AXValueGetTypeID() &&
              AXValueGetValue((AXValueRef)value, kAXValueCFRangeType, out) &&
              out->location >= 0 && out->length >= 0;
    CFRelease(value);
    return ok;
}

static NSString *ax_string(AXUIElementRef elem, CFRange range) {
    AXValueRef value = AXValueCreate(kAXValueCFRangeType, &range);
    if (!value) return nil;
    CFTypeRef raw = NULL;
    AXUIElementCopyParameterizedAttributeValue(elem, kAXStringForRangeParameterizedAttribute, value, &raw);
    CFRelease(value);
    if (!raw) return nil;
    id object = CFBridgingRelease(raw);
    return [object isKindOfClass:NSString.class] ? object : nil;
}

static uint64_t remember_target(AXUIElementRef elem, const char *source) {
    CFRange range;
    if (!source || !ax_editable(elem) || !ax_range(elem, &range) || !range.length) return 0;
    NSString *original = ax_string(elem, range);
    if (!original || original.length != (NSUInteger)range.length) return 0;
    NSCharacterSet *padding = [NSCharacterSet characterSetWithCharactersInString:@" \t\r\n"];
    NSString *trimmed = [original stringByTrimmingCharactersInSet:padding];
    if (!trimmed.length || ![trimmed isEqualToString:[NSString stringWithUTF8String:source]]) return 0;
    NSRange inner = [original rangeOfString:trimmed options:NSLiteralSearch];
    if (inner.location == NSNotFound) return 0;

    pthread_mutex_lock(&g_focus_lock);
    if (g_sel_elem) CFRelease(g_sel_elem);
    g_sel_elem = (AXUIElementRef)CFRetain(elem);
    g_sel_range = range;
    g_inner_range = inner;
    g_original = original;
    g_applied = nil;
    uint64_t token = ++g_target_id;
    pthread_mutex_unlock(&g_focus_lock);
    return token;
}

static bool ax_select(AXUIElementRef elem, CFRange range) {
    AXValueRef value = AXValueCreate(kAXValueCFRangeType, &range);
    if (!value) return false;
    AXError status = AXUIElementSetAttributeValue(elem, kAXSelectedTextRangeAttribute, value);
    CFRelease(value);
    return status == kAXErrorSuccess;
}

static bool write_selection(const char *source, const char *result, bool undo) {
    AXUIElementRef elem = g_sel_elem;
    if (!elem || !ax_editable(elem) || undo != (g_applied != nil)) return false;
    NSString *input = [NSString stringWithUTF8String:source];
    NSString *output = [NSString stringWithUTF8String:result];
    if (!input.length || !output.length) return false;
    if (![[g_original substringWithRange:g_inner_range] isEqualToString:input]) return false;
    NSString *replacement = [g_original stringByReplacingCharactersInRange:g_inner_range withString:output];
    if (undo && ![replacement isEqualToString:g_applied]) return false;
    NSString *expected = undo ? g_applied : g_original;
    CFRange range = CFRangeMake(g_sel_range.location, expected.length), current;
    if (!ax_range(elem, &current) || ![ax_string(elem, range) isEqualToString:expected]) return false;
    if (current.location != range.location || current.length != range.length) {
        if (!undo || current.length || current.location != range.location + range.length) return false;
        if (!ax_select(elem, range)) return false;
    }
    if (!ax_range(elem, &current) || current.location != range.location ||
        current.length != range.length || ![ax_string(elem, range) isEqualToString:expected]) return false;
    NSString *next = undo ? g_original : replacement;
    if (AXUIElementSetAttributeValue(elem, kAXSelectedTextAttribute, (__bridge CFStringRef)next) != kAXErrorSuccess) return false;
    if (undo && ax_range(elem, &current) && !current.length &&
        current.location == g_sel_range.location + g_sel_range.length &&
        [ax_string(elem, g_sel_range) isEqualToString:g_original]) {
        ax_select(elem, g_sel_range);
    }
    g_applied = undo ? nil : replacement;
    return true;
}

static char *try_ax_selection(uint64_t *target) {
    AXUIElementRef sys = AXUIElementCreateSystemWide();
    if (!sys) return NULL;
    AXUIElementSetMessagingTimeout(sys, 0.06f);
    char *result = NULL;
    CFTypeRef focused = NULL;
    if (AXUIElementCopyAttributeValue(sys, kAXFocusedUIElementAttribute, &focused) == kAXErrorSuccess && focused) {
        if (CFGetTypeID(focused) == AXUIElementGetTypeID()) {
            AXUIElementSetMessagingTimeout((AXUIElementRef)focused, 0.06f);
            result = copy_selected_from_element((AXUIElementRef)focused);
            if (target && result) *target = remember_target((AXUIElementRef)focused, result);
        }
        CFRelease(focused);
    }
    if (!result) {
        CFTypeRef window = NULL;
        if (AXUIElementCopyAttributeValue(sys, kAXFocusedWindowAttribute, &window) == kAXErrorSuccess && window) {
            if (CFGetTypeID(window) == AXUIElementGetTypeID()) {
                AXUIElementSetMessagingTimeout((AXUIElementRef)window, 0.06f);
                result = copy_selected_from_element((AXUIElementRef)window);
            }
            CFRelease(window);
        }
    }
    CFRelease(sys);
    return result;
}

static void send_cmd_c(void) {
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateCombinedSessionState);
    CGEventRef down = CGEventCreateKeyboardEvent(src, (CGKeyCode)kVK_ANSI_C, true);
    CGEventRef up = CGEventCreateKeyboardEvent(src, (CGKeyCode)kVK_ANSI_C, false);
    if (down) CGEventSetFlags(down, kCGEventFlagMaskCommand);
    if (up) CGEventSetFlags(up, kCGEventFlagMaskCommand);
    if (down) CGEventPost(kCGHIDEventTap, down);
    usleep(1500);
    if (up) CGEventPost(kCGHIDEventTap, up);
    if (down) CFRelease(down);
    if (up) CFRelease(up);
    if (src) CFRelease(src);
}

static char *capture_via_clipboard_fallback(int target_pid) {
    @autoreleasepool {
        NSString *text = koto_copy_via_pasteboard(NSPasteboard.generalPasteboard, target_pid, ^{ send_cmd_c(); });
        return trim_utf8_dup(text.UTF8String);
    }
}

static koto_selection capture_selection_internal(bool allow_clipboard_fallback, bool skip_ignored) {
    koto_selection res;
    memset(&res, 0, sizeof res);
    @autoreleasepool {
        NSRunningApplication *front = NSWorkspace.sharedWorkspace.frontmostApplication;
        if (!front || front.processIdentifier == NSProcessInfo.processInfo.processIdentifier) {
            return res;
        }
        NSString *appName = front.localizedName;
        NSString *bundleID = front.bundleIdentifier;
        if (is_sensitive_bundle(bundleID) || (skip_ignored && is_ignored_bundle(bundleID))) {
            return res;
        }
        res.app_name = dup_ns(appName);
        res.bundle_id = dup_ns(bundleID);

        uint64_t target = 0;
        char *text = try_ax_selection(&target);
        if (!text && allow_clipboard_fallback) {
            text = capture_via_clipboard_fallback((int)front.processIdentifier);
        }
        res.text = text;
        res.target_id = target;
        res.writable = target != 0;
    }
    return res;
}

koto_selection koto_capture_selection(bool allow_clipboard_fallback) {
    return capture_selection_internal(allow_clipboard_fallback, false);
}

void koto_free_selection(koto_selection *sel) {
    if (!sel) return;
    free(sel->text);
    free(sel->app_name);
    free(sel->bundle_id);
    memset(sel, 0, sizeof *sel);
}

void koto_release_target(uint64_t target_id) {
    if (!target_id) return;
    pthread_mutex_lock(&g_focus_lock);
    if (target_id == g_target_id) {
        if (g_sel_elem) CFRelease(g_sel_elem);
        g_sel_elem = NULL;
        g_original = g_applied = nil;
        ++g_target_id;
    }
    pthread_mutex_unlock(&g_focus_lock);
}

bool koto_replace_text(uint64_t target_id, const char *source, const char *result, bool undo) {
    pthread_mutex_lock(&g_focus_lock);
    bool ok = target_id && target_id == g_target_id && source && result && write_selection(source, result, undo);
    pthread_mutex_unlock(&g_focus_lock);
    return ok;
}

static void on_global_mouse(NSEvent *e) {
    bool hook_on = g_hook_enabled;
    bool overlay_on = atomic_load_explicit(&g_overlay_visible, memory_order_relaxed);
    if (!hook_on && !overlay_on) return;

    NSEventType type = e.type;
    NSPoint p = [NSEvent mouseLocation];
    bool own = is_own_window_at(p);

    if (type == NSEventTypeLeftMouseDown) {
        atomic_fetch_add_explicit(&g_sel_gen, 1, memory_order_relaxed);
        if (overlay_on && !own) kotoGoOnClickOutside();
        g_is_down = true;
        g_down_pt = p;
        g_down_time = e.timestamp;
    } else if (type == NSEventTypeRightMouseDown || type == NSEventTypeOtherMouseDown) {
        if (overlay_on && !own) kotoGoOnClickOutside();
    } else if (type == NSEventTypeLeftMouseUp && g_is_down) {
        g_is_down = false;
        if (hook_on && !own && is_selectable_cocoa(p)) {
            double dx = p.x - g_down_pt.x;
            double dy = p.y - g_down_pt.y;
            double dt = e.timestamp - g_down_time;
            bool drag_sel = (dx * dx + dy * dy >= 12.0 * 12.0) && dt >= 0.05 && dt <= 4.5;

            double ux = p.x - g_last_up_pt.x;
            double uy = p.y - g_last_up_pt.y;
            double udt = e.timestamp - g_last_up_time;
            bool dbl_sel = (g_last_up_time != 0) &&
                           (udt <= [NSEvent doubleClickInterval]) &&
                           (ux * ux + uy * uy <= 6.0 * 6.0) &&
                           (dt < 0.3);

            if (drag_sel || dbl_sel) {
                int x = 0, y = 0;
                cocoa_to_plat(p, &x, &y);
                bool upward = drag_sel && dy > 8.0; // more than a wobble along one line
                uint64_t gen = atomic_fetch_add_explicit(&g_sel_gen, 1, memory_order_relaxed) + 1;
                dispatch_async(selection_queue(), ^{
                    usleep(30000);
                    if (atomic_load_explicit(&g_sel_gen, memory_order_relaxed) != gen) return;
                    koto_selection sel = capture_selection_internal(true, true);
                    if (sel.text && sel.text[0] && atomic_load_explicit(&g_sel_gen, memory_order_relaxed) == gen) {
                        kotoGoOnMouseSelect(x, y, upward, sel.text, sel.app_name, sel.bundle_id, sel.target_id, sel.writable);
                    } else {
                        koto_release_target(sel.target_id);
                    }
                    koto_free_selection(&sel);
                });
            }
        }
        g_last_up_pt = p;
        g_last_up_time = e.timestamp;
    }
}

bool koto_start_mouse_monitor(void) {
    if (g_hook_enabled && !AXIsProcessTrusted()) {
        NSDictionary *opts = @{ (__bridge NSString *)kAXTrustedCheckOptionPrompt : @YES };
        AXIsProcessTrustedWithOptions((__bridge CFDictionaryRef)opts);
    }
    if (!g_mouse_monitor) {
        NSEventMask mask = NSEventMaskLeftMouseDown | NSEventMaskLeftMouseUp |
                           NSEventMaskRightMouseDown | NSEventMaskOtherMouseDown;
        g_mouse_monitor = [NSEvent addGlobalMonitorForEventsMatchingMask:mask
                                                                 handler:^(NSEvent *e) {
                                                                     on_global_mouse(e);
                                                                 }];
    }
    return g_mouse_monitor != nil;
}

void koto_stop_mouse_monitor(void) {
    if (g_mouse_monitor) {
        [NSEvent removeMonitor:g_mouse_monitor];
        g_mouse_monitor = nil;
    }
}

void koto_set_mouse_monitor_enabled(bool enabled) {
    g_hook_enabled = enabled;
    if (!enabled) {
        atomic_fetch_add_explicit(&g_sel_gen, 1, memory_order_relaxed);
    }
}

void koto_set_overlay_visible(bool visible) {
    atomic_store_explicit(&g_overlay_visible, visible, memory_order_relaxed);
}

void koto_cursor_pos(int *x, int *y) {
    NSPoint p = [NSEvent mouseLocation];
    cocoa_to_plat(p, x, y);
}

void koto_set_desktop_level(uintptr_t window, bool desktop) {
    NSWindow *w = (__bridge NSWindow *)(void *)window;
    if (!w) return;
    NSWindowCollectionBehavior all = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorIgnoresCycle;
    if (desktop) {
        // Above the icons, whose window would take the clicks, and in place
        // while Mission Control or Show Desktop moves the others.
        w.collectionBehavior = all | NSWindowCollectionBehaviorStationary | NSWindowCollectionBehaviorFullScreenNone;
        w.level = CGWindowLevelForKey(kCGDesktopIconWindowLevelKey) + 1;
    } else {
        w.collectionBehavior = all | NSWindowCollectionBehaviorTransient | NSWindowCollectionBehaviorFullScreenAuxiliary;
        w.level = NSFloatingWindowLevel;
    }
}

bool koto_accessibility_trusted(void) {
    return AXIsProcessTrusted();
}

void koto_request_accessibility(void) {
    NSDictionary *opts = @{ (__bridge NSString *)kAXTrustedCheckOptionPrompt : @YES };
    AXIsProcessTrustedWithOptions((__bridge CFDictionaryRef)opts);
    NSURL *url = [NSURL URLWithString:@"x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"];
    if (url) [[NSWorkspace sharedWorkspace] openURL:url];
}

bool koto_screen_capture_trusted(void) {
    return CGPreflightScreenCaptureAccess();
}

void koto_request_screen_capture(void) {
    CGRequestScreenCaptureAccess();
    NSURL *url = [NSURL URLWithString:@"x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture"];
    if (url) [[NSWorkspace sharedWorkspace] openURL:url];
}

/* ---- AVFoundation Speech & Vision OCR via dlopen ---- */

@protocol KotoSpeechVoice <NSObject>
@end

@protocol KotoSpeechUtterance <NSObject>
@property (nonatomic, strong) id<KotoSpeechVoice> voice;
@property (nonatomic, assign) float rate;
@end

@protocol KotoSpeechSynthesizer <NSObject>
@property (nonatomic, weak) id delegate;
@property (nonatomic, readonly, getter=isSpeaking) BOOL speaking;
- (void)speakUtterance:(id<KotoSpeechUtterance>)utterance;
- (BOOL)stopSpeakingAtBoundary:(NSInteger)boundary;
@end

@protocol KotoSpeechClassMethods
+ (id)speechUtteranceWithString:(NSString *)string;
+ (id)voiceWithLanguage:(NSString *)languageCode;
@end

@interface KotoSpeechDelegate : NSObject
@end

static id<KotoSpeechSynthesizer> g_speech = nil;
static KotoSpeechDelegate *g_speech_delegate = nil;

@implementation KotoSpeechDelegate
- (void)speechSynthesizer:(id)synthesizer didFinishSpeechUtterance:(id)utterance {
    (void)synthesizer;
    (void)utterance;
    dispatch_async(dispatch_get_main_queue(), ^{
        if (g_speech && !g_speech.isSpeaking) {
            g_speech.delegate = nil;
            g_speech = nil;
        }
    });
}
- (void)speechSynthesizer:(id)synthesizer didCancelSpeechUtterance:(id)utterance {
    (void)synthesizer;
    (void)utterance;
    dispatch_async(dispatch_get_main_queue(), ^{
        if (g_speech && !g_speech.isSpeaking) {
            g_speech.delegate = nil;
            g_speech = nil;
        }
    });
}
@end

static void *load_avfoundation(float *default_rate_out) {
    static void *av_handle = NULL;
    static float default_rate = 0.5f;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        av_handle = dlopen("/System/Library/Frameworks/AVFoundation.framework/AVFoundation", RTLD_LAZY);
        if (av_handle) {
            const float *p = (const float *)dlsym(av_handle, "AVSpeechUtteranceDefaultSpeechRate");
            if (p) default_rate = *p;
        }
    });
    if (default_rate_out) *default_rate_out = default_rate;
    return av_handle;
}

bool koto_speak(const char *text, const char *locale) {
    if (!text || !text[0]) return false;
    @autoreleasepool {
        float default_rate = 0.5f;
        if (!load_avfoundation(&default_rate)) return false;
        Class synth_cls = NSClassFromString(@"AVSpeechSynthesizer");
        Class utt_cls = NSClassFromString(@"AVSpeechUtterance");
        Class voice_cls = NSClassFromString(@"AVSpeechSynthesisVoice");
        if (!synth_cls || !utt_cls) return false;

        if (!g_speech) {
            g_speech = (id<KotoSpeechSynthesizer>)[[synth_cls alloc] init];
            if (!g_speech_delegate) g_speech_delegate = [[KotoSpeechDelegate alloc] init];
            g_speech.delegate = g_speech_delegate;
        }
        if (g_speech.isSpeaking) {
            [g_speech stopSpeakingAtBoundary:0];
        }
        NSString *s = [NSString stringWithUTF8String:text];
        if (!s) return false;
        id<KotoSpeechUtterance> u = (id<KotoSpeechUtterance>)[(id)utt_cls speechUtteranceWithString:s];
        if (!u) return false;
        if (locale && locale[0] && voice_cls) {
            NSString *loc = [NSString stringWithUTF8String:locale];
            if (loc) {
                id<KotoSpeechVoice> voice = (id<KotoSpeechVoice>)[(id)voice_cls voiceWithLanguage:loc];
                if (voice) u.voice = voice;
            }
        }
        u.rate = default_rate;
        [g_speech speakUtterance:u];
    }
    return true;
}

void koto_stop_speaking(void) {
    if (g_speech && g_speech.isSpeaking) {
        [g_speech stopSpeakingAtBoundary:0];
    }
}

static void *load_vision(void) {
    static void *vn_handle = NULL;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        vn_handle = dlopen("/System/Library/Frameworks/Vision.framework/Vision", RTLD_LAZY);
    });
    return vn_handle;
}

@protocol KotoVNRecognizedText <NSObject>
@property (nonatomic, readonly, copy) NSString *string;
@end

@protocol KotoVNRecognizedTextObservation <NSObject>
@property (nonatomic, readonly) CGRect boundingBox;
- (NSArray<id<KotoVNRecognizedText>> *)topCandidates:(NSUInteger)maxCandidateCount;
@end

@protocol KotoVNRecognizeTextRequest <NSObject>
@property (nonatomic, assign) NSInteger recognitionLevel;
@property (nonatomic, assign) BOOL usesLanguageCorrection;
@property (nonatomic, assign) BOOL automaticallyDetectsLanguage;
@property (nonatomic, copy) NSArray<NSString *> *recognitionLanguages;
@property (nonatomic, assign) NSUInteger revision;
@property (nonatomic, readonly, copy) NSArray<id<KotoVNRecognizedTextObservation>> *results;
@end

@protocol KotoVNImageRequestHandler <NSObject>
- (instancetype)initWithCGImage:(CGImageRef)image options:(NSDictionary *)options;
- (BOOL)performRequests:(NSArray *)requests error:(NSError **)error;
@end

static NSString *ocr_lang_norm(const char *code) {
    if (!code || !code[0]) return nil;
    if (strncasecmp(code, "vi", 2) == 0) return @"vi-VT";
    if (strncasecmp(code, "zh", 2) == 0) {
        if (strcasestr(code, "tw") || strcasestr(code, "hant")) return @"zh-Hant";
        return @"zh-Hans";
    }
    return [NSString stringWithUTF8String:code];
}

char *koto_scan_screen_ocr(const char *locale_a, const char *locale_b, char **err_out) {
    if (err_out) *err_out = NULL;
    if (!koto_screen_capture_trusted()) {
        koto_request_screen_capture();
        if (err_out) *err_out = strdup("Allow Screen Recording for Koto in System Settings -> Privacy & Security.");
        return NULL;
    }
    @autoreleasepool {
        NSString *tmp = [NSTemporaryDirectory()
            stringByAppendingPathComponent:[NSString stringWithFormat:@"koto-scan-%@.png", [NSUUID UUID].UUIDString]];
        if (!tmp) return NULL;

        NSTask *task = [[NSTask alloc] init];
        task.executableURL = [NSURL fileURLWithPath:@"/usr/sbin/screencapture"];
        task.arguments = @[ @"-i", @"-x", @"-t", @"png", tmp ];
        NSError *err = nil;
        BOOL launched = [task launchAndReturnError:&err];
        if (launched) [task waitUntilExit];

        NSFileManager *fm = [NSFileManager defaultManager];
        if (!launched || task.terminationStatus != 0 || ![fm fileExistsAtPath:tmp]) {
            [fm removeItemAtPath:tmp error:nil];
            return NULL; /* cancelled by user */
        }

        NSImage *image = [[NSImage alloc] initWithContentsOfFile:tmp];
        [fm removeItemAtPath:tmp error:nil];
        if (!image) {
            if (err_out) *err_out = strdup("Couldn't read the captured image.");
            return NULL;
        }
        CGImageRef cg = [image CGImageForProposedRect:NULL context:nil hints:nil];
        if (!cg || !load_vision()) {
            if (err_out) *err_out = strdup("Couldn't read text from the screen.");
            return NULL;
        }
        Class req_cls = NSClassFromString(@"VNRecognizeTextRequest");
        Class handler_cls = NSClassFromString(@"VNImageRequestHandler");
        if (!req_cls || !handler_cls) {
            if (err_out) *err_out = strdup("Vision OCR framework unavailable.");
            return NULL;
        }

        id<KotoVNRecognizeTextRequest> req = (id<KotoVNRecognizeTextRequest>)[[req_cls alloc] init];
        req.recognitionLevel = 0;
        req.usesLanguageCorrection = YES;
        if (@available(macOS 13.0, *)) req.automaticallyDetectsLanguage = YES;
        NSMutableArray<NSString *> *langs = [NSMutableArray array];
        NSString *la = ocr_lang_norm(locale_a);
        NSString *lb = ocr_lang_norm(locale_b);
        if (la) [langs addObject:la];
        if (lb && ![langs containsObject:lb]) [langs addObject:lb];
        if (![langs containsObject:@"en-US"]) [langs addObject:@"en-US"];
        req.recognitionLanguages = langs;
        req.revision = 3;

        id<KotoVNImageRequestHandler> handler = (id<KotoVNImageRequestHandler>)[[handler_cls alloc] initWithCGImage:cg options:@{}];
        NSError *vision_err = nil;
        if (![handler performRequests:@[req] error:&vision_err]) {
            if (err_out) *err_out = strdup("Couldn't read text from the screen.");
            return NULL;
        }

        NSArray<id<KotoVNRecognizedTextObservation>> *obs = [req.results
            sortedArrayUsingComparator:^NSComparisonResult(id<KotoVNRecognizedTextObservation> a,
                                                           id<KotoVNRecognizedTextObservation> b) {
                CGFloat ay = a.boundingBox.origin.y;
                CGFloat by = b.boundingBox.origin.y;
                if (fabs(ay - by) > 0.01) return ay > by ? NSOrderedAscending : NSOrderedDescending;
                CGFloat ax = a.boundingBox.origin.x;
                CGFloat bx = b.boundingBox.origin.x;
                if (ax < bx) return NSOrderedAscending;
                if (ax > bx) return NSOrderedDescending;
                return NSOrderedSame;
            }];
        NSMutableArray<NSString *> *pieces = [NSMutableArray array];
        for (id<KotoVNRecognizedTextObservation> o in obs) {
            id<KotoVNRecognizedText> best = [[o topCandidates:1] firstObject];
            if (best.string.length > 0) [pieces addObject:best.string];
        }
        NSString *joined = [pieces componentsJoinedByString:@"\n"];
        const char *utf8 = joined.UTF8String;
        if (!utf8 || !utf8[0]) {
            if (err_out) *err_out = strdup("No text found in that area.");
            return NULL;
        }
        return strdup(utf8);
    }
}
