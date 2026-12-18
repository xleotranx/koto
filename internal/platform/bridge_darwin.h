#ifndef KOTO_BRIDGE_DARWIN_H
#define KOTO_BRIDGE_DARWIN_H

#include <stdbool.h>
#include <stdint.h>

typedef struct koto_selection {
    char *text;
    char *app_name;
    char *bundle_id;
    uint64_t target_id;
    bool writable;
} koto_selection;

void koto_free_selection(koto_selection *sel);
koto_selection koto_capture_selection(bool allow_clipboard_fallback);
void koto_release_target(uint64_t target_id);
bool koto_replace_text(uint64_t target_id, const char *source, const char *result, bool undo);

bool koto_start_mouse_monitor(void);
void koto_stop_mouse_monitor(void);
void koto_set_mouse_monitor_enabled(bool enabled);
void koto_set_ignored_bundles(const char *lines);
void koto_set_overlay_visible(bool visible);
void koto_cursor_pos(int *x, int *y);
void koto_set_desktop_level(uintptr_t window, bool desktop);

bool koto_accessibility_trusted(void);
void koto_request_accessibility(void);
bool koto_screen_capture_trusted(void);
void koto_request_screen_capture(void);

/* Returns malloc'd UTF-8 text on success, or sets *err_out (also malloc'd). */
char *koto_scan_screen_ocr(const char *locale_a, const char *locale_b, char **err_out);
bool koto_speak(const char *text, const char *locale);
void koto_stop_speaking(void);

#endif
