#ifndef KOTO_BRIDGE_DARWIN_H
#define KOTO_BRIDGE_DARWIN_H

#include <stdbool.h>
#include <stdint.h>

void koto_cursor_pos(int *x, int *y);
void koto_set_desktop_level(uintptr_t window, bool desktop);

bool koto_screen_capture_trusted(void);
void koto_request_screen_capture(void);

/* Returns malloc'd UTF-8 text on success, or sets *err_out (also malloc'd). */
char *koto_scan_screen_ocr(const char *locale_a, const char *locale_b, char **err_out);
bool koto_speak(const char *text, const char *locale);
void koto_stop_speaking(void);

#endif
