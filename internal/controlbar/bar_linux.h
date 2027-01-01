#include <gtk/gtk.h>

typedef struct Bar Bar;

int bar_init(int rtl);
int bar_monitors(void);
Bar *bar_new(int monitor, const char *title, int fullscreen);
void bar_button(Bar *b, const char *action, const char *icon, const char *tip, int on);
void bar_show(Bar *b);
// These two may be called from any thread. bar_post_update frees its strings.
void bar_post_update(int clipboard, char *tip, char *status);
void bar_post_quit(void);
