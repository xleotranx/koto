// Exercises in-place Replace and Undo against a fake text field, without the
// Accessibility permission. Built and run by native_darwin_test.go.
#import <ApplicationServices/ApplicationServices.h>
#import <Carbon/Carbon.h>
#import <Cocoa/Cocoa.h>

static NSMutableString *field; // the text of the focused field
static CFRange selection;
static bool secure = false;
static bool settable = true;

static AXError fake_copy_attribute(AXUIElementRef elem, CFStringRef name, CFTypeRef *out) {
    if (CFEqual(name, kAXSubroleAttribute) && secure) {
        *out = CFRetain(kAXSecureTextFieldSubrole);
        return kAXErrorSuccess;
    }
    if (CFEqual(name, kAXSelectedTextRangeAttribute)) {
        *out = AXValueCreate(kAXValueCFRangeType, &selection);
        return kAXErrorSuccess;
    }
    return kAXErrorAttributeUnsupported;
}

static AXError fake_copy_parameterized(AXUIElementRef elem, CFStringRef name, CFTypeRef arg, CFTypeRef *out) {
    CFRange r;
    AXValueGetValue((AXValueRef)arg, kAXValueCFRangeType, &r);
    if (r.location + r.length > (CFIndex)field.length) return kAXErrorIllegalArgument;
    *out = CFBridgingRetain([field substringWithRange:NSMakeRange(r.location, r.length)]);
    return kAXErrorSuccess;
}

static AXError fake_set_attribute(AXUIElementRef elem, CFStringRef name, CFTypeRef value) {
    if (CFEqual(name, kAXSelectedTextRangeAttribute)) {
        AXValueGetValue((AXValueRef)value, kAXValueCFRangeType, &selection);
        return kAXErrorSuccess;
    }
    NSString *text = (__bridge NSString *)value;
    [field replaceCharactersInRange:NSMakeRange(selection.location, selection.length) withString:text];
    selection = CFRangeMake(selection.location + text.length, 0); // the caret moves past the text
    return kAXErrorSuccess;
}

static AXError fake_is_settable(AXUIElementRef elem, CFStringRef name, Boolean *out) {
    *out = settable;
    return kAXErrorSuccess;
}

#define AXUIElementCopyAttributeValue fake_copy_attribute
#define AXUIElementCopyParameterizedAttributeValue fake_copy_parameterized
#define AXUIElementSetAttributeValue fake_set_attribute
#define AXUIElementIsAttributeSettable fake_is_settable
#include "../bridge_darwin.m"
#include "../clipboard_darwin.m"

void kotoGoOnMouseSelect(int x, int y, bool upward, char *text, char *app, char *bundle, uint64_t target, bool writable) {}
void kotoGoOnClickOutside(void) {}

static int failures = 0;

static void check(bool ok, const char *what) {
    if (ok) return;
    failures++;
    printf("FAIL: %s (field: \"%s\")\n", what, field.UTF8String);
}

static bool field_is(NSString *want) { return [field isEqualToString:want]; }

// select_text selects part of a fresh field and returns its target, or 0.
static uint64_t select_text(NSString *text, NSString *part, const char *captured) {
    field = [text mutableCopy];
    NSRange r = [text rangeOfString:part];
    selection = CFRangeMake(r.location, r.length);
    return remember_target((__bridge AXUIElementRef)NSNull.null, captured);
}

int main(void) {
    @autoreleasepool {
        uint64_t id = select_text(@"say hello now", @"hello", "hello");
        check(id != 0, "captures an editable selection");
        check(koto_replace_text(id, "hello", "good morning", false) && field_is(@"say good morning now"), "replaces the selection");
        check(!koto_replace_text(id, "hello", "again", false) && field_is(@"say good morning now"), "does not replace twice");
        check(!koto_replace_text(id, "hello", "other", true) && field_is(@"say good morning now"), "does not undo a text it did not write");
        check(koto_replace_text(id, "hello", "good morning", true) && field_is(@"say hello now"), "undoes");
        check(koto_replace_text(id, "hello", "hi", false) && field_is(@"say hi now"), "replaces again after undo");

        id = select_text(@"a  word \nb", @"  word \n", "word");
        check(koto_replace_text(id, "word", "term", false) && field_is(@"a  term \nb"), "keeps the space around the selection");
        check(koto_replace_text(id, "word", "term", true) && field_is(@"a  word \nb"), "restores the space around the selection");

        id = select_text(@"👋 héllo 世界", @"héllo", "héllo");
        check(koto_replace_text(id, "héllo", "再见", false) && field_is(@"👋 再见 世界"), "replaces next to non-ASCII text");

        id = select_text(@"say hello now", @"hello", "hello");
        [field setString:@"now say hello"];
        check(!koto_replace_text(id, "hello", "bye", false) && field_is(@"now say hello"), "leaves a field that changed alone");

        id = select_text(@"hello hello", @"hello", "hello");
        selection = CFRangeMake(6, 5);
        check(!koto_replace_text(id, "hello", "bye", false) && field_is(@"hello hello"), "leaves another selection alone");

        id = select_text(@"say hello now", @"hello", "hello");
        check(koto_replace_text(id, "hello", "bye", false), "replaces before an edit");
        [field replaceCharactersInRange:NSMakeRange(4, 3) withString:@"BYE"];
        check(!koto_replace_text(id, "hello", "bye", true) && field_is(@"say BYE now"), "does not undo over the user's edit");

        uint64_t old = select_text(@"one two", @"one", "one");
        id = select_text(@"one two", @"two", "two");
        check(!koto_replace_text(old, "one", "1", false) && field_is(@"one two"), "ignores an old target");
        koto_release_target(id);
        check(!koto_replace_text(id, "two", "2", false) && field_is(@"one two"), "ignores a released target");

        check(select_text(@"say hello now", @"hello", "other") == 0, "refuses a capture that differs from the selection");
        secure = true;
        check(select_text(@"secret", @"secret", "secret") == 0, "refuses a password field");
        secure = false;
        settable = false;
        check(select_text(@"read only", @"only", "only") == 0, "refuses a read-only field");
    }
    return failures != 0;
}
