//go:build darwin && cgo

#import <Cocoa/Cocoa.h>
#import <ApplicationServices/ApplicationServices.h>

#include "bridge_darwin.h"

#include <dlfcn.h>
#include <math.h>
#include <stdlib.h>
#include <string.h>

static CGFloat main_screen_top(void) {
    NSScreen *screen = NSScreen.screens.firstObject;
    return screen ? screen.frame.size.height : 0;
}

static void cocoa_to_plat(NSPoint p, int *x, int *y) {
    *x = (int)lround(p.x);
    *y = (int)lround(main_screen_top() - p.y);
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
