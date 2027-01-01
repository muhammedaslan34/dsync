#include "bar_linux.h"

#include <gdk/gdkx.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

// How long the bar stays open: when it first appears (so people notice
// it), after the pointer leaves, and while it shows a message.
enum { INTRO_MS = 4000, LEAVE_MS = 700, STATUS_MS = 2500, NAME_CHARS = 26 };

struct Bar {
	GtkWidget *window, *handle, *tools, *name, *clip;
	char *title;
	GdkRectangle area; // where the bar goes: the middle of this one's top edge
	guint close_timer, status_timer;
	gboolean inside, open;
};

static GPtrArray *bars;

static const char css[] =
	"window { background: transparent; }"
	".bar { background: rgba(24,24,27,.96); color: #fafafa; padding: 5px 8px;"
	"  border-radius: 0 0 12px 12px; }"
	".bar label { color: #fafafa; padding: 0 8px; }"
	".bar label.status { color: #86efac; }"
	".bar button { background: transparent; border: none; box-shadow: none; text-shadow: none;"
	"  -gtk-icon-shadow: none; outline: none; color: #e4e4e7; border-radius: 8px;"
	"  min-width: 22px; min-height: 22px; padding: 6px; margin: 0 1px; }"
	".bar button:hover { background: rgba(255,255,255,.16); }"
	".bar button.on { background: #2563eb; color: #fff; }"
	".bar button.on:hover { background: #3b82f6; }"
	".bar button.stop:hover { background: #dc2626; color: #fff; }"
	".handle { background: rgba(24,24,27,.75); border: 1px solid rgba(255,255,255,.35);"
	"  border-top: none; border-radius: 0 0 6px 6px; min-width: 96px; min-height: 5px; }";

int bar_init(int rtl) {
	if (!gtk_init_check(NULL, NULL)) return 0;
	gtk_widget_set_default_direction(rtl ? GTK_TEXT_DIR_RTL : GTK_TEXT_DIR_LTR);
	GtkCssProvider *p = gtk_css_provider_new();
	gtk_css_provider_load_from_data(p, css, -1, NULL);
	gtk_style_context_add_provider_for_screen(gdk_screen_get_default(), GTK_STYLE_PROVIDER(p),
		GTK_STYLE_PROVIDER_PRIORITY_APPLICATION);
	g_object_unref(p);
	bars = g_ptr_array_new();
	return 1;
}

int bar_monitors(void) { return gdk_display_get_n_monitors(gdk_display_get_default()); }

// Closed, only the handle takes the pointer; everything around it goes to
// the window below.
static void update_input(Bar *b) {
	cairo_region_t *r = NULL;
	if (!b->open) {
		cairo_rectangle_int_t a = {0, 0, gtk_widget_get_allocated_width(b->handle), gtk_widget_get_allocated_height(b->handle)};
		gtk_widget_translate_coordinates(b->handle, b->window, 0, 0, &a.x, &a.y);
		r = cairo_region_create_rectangle(&a);
	}
	gtk_widget_input_shape_combine_region(b->window, r);
	if (r) cairo_region_destroy(r);
}

// The window keeps its size and only what it shows changes: XWayland can
// leave a window black over a fullscreen one after it is resized.
static void set_open(Bar *b, gboolean open) {
	b->open = open;
	gtk_widget_set_opacity(b->tools, open ? 1 : 0);
	gtk_widget_set_opacity(b->handle, open ? 0 : 1);
	update_input(b);
}

static gboolean close_now(gpointer data) {
	Bar *b = data;
	b->close_timer = 0;
	if (!b->inside) set_open(b, FALSE);
	return G_SOURCE_REMOVE;
}

static void close_after(Bar *b, guint ms) {
	if (b->close_timer) g_source_remove(b->close_timer);
	b->close_timer = g_timeout_add(ms, close_now, b);
}

static gboolean on_cross(GtkWidget *w, GdkEventCrossing *e, gpointer data) {
	Bar *b = data;
	if (e->detail == GDK_NOTIFY_INFERIOR) return FALSE; // onto one of its buttons
	b->inside = e->type == GDK_ENTER_NOTIFY;
	if (b->inside) set_open(b, TRUE);
	else close_after(b, LEAVE_MS);
	return FALSE;
}

static void on_click(GtkButton *button, gpointer data) {
	puts(g_object_get_data(G_OBJECT(button), "action"));
	fflush(stdout);
}

static void set_class(GtkWidget *w, const char *class, gboolean on) {
	GtkStyleContext *c = gtk_widget_get_style_context(w);
	if (on) gtk_style_context_add_class(c, class);
	else gtk_style_context_remove_class(c, class);
}

Bar *bar_new(int monitor, const char *title, int fullscreen) {
	Bar *b = g_new0(Bar, 1);
	GdkMonitor *m = gdk_display_get_monitor(gdk_display_get_default(), monitor);
	// Over a window, stay below the desktop's own top panel.
	if (fullscreen) gdk_monitor_get_geometry(m, &b->area);
	else gdk_monitor_get_workarea(m, &b->area);

	b->window = gtk_window_new(GTK_WINDOW_POPUP); // override-redirect: always on top
	gtk_window_set_title(GTK_WINDOW(b->window), "dsync control bar");
	GdkVisual *rgba = gdk_screen_get_rgba_visual(gtk_widget_get_screen(b->window));
	if (rgba) gtk_widget_set_visual(b->window, rgba);
	gtk_widget_set_app_paintable(b->window, TRUE);
	gtk_widget_add_events(b->window, GDK_ENTER_NOTIFY_MASK | GDK_LEAVE_NOTIFY_MASK);
	g_signal_connect(b->window, "enter-notify-event", G_CALLBACK(on_cross), b);
	g_signal_connect(b->window, "leave-notify-event", G_CALLBACK(on_cross), b);

	GtkWidget *stack = gtk_overlay_new();
	gtk_container_add(GTK_CONTAINER(b->window), stack);
	b->tools = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 0);
	set_class(b->tools, "bar", TRUE);
	gtk_container_add(GTK_CONTAINER(stack), b->tools);
	b->handle = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 0);
	set_class(b->handle, "handle", TRUE);
	gtk_widget_set_halign(b->handle, GTK_ALIGN_CENTER);
	gtk_widget_set_valign(b->handle, GTK_ALIGN_START);
	gtk_overlay_add_overlay(GTK_OVERLAY(stack), b->handle);
	gtk_overlay_set_overlay_pass_through(GTK_OVERLAY(stack), b->handle, TRUE);

	// Messages take the name's place for a moment, so it has a fixed width.
	b->title = g_strdup(title);
	b->name = gtk_label_new(title);
	gtk_label_set_ellipsize(GTK_LABEL(b->name), PANGO_ELLIPSIZE_END);
	gtk_label_set_width_chars(GTK_LABEL(b->name), NAME_CHARS);
	gtk_label_set_max_width_chars(GTK_LABEL(b->name), NAME_CHARS);
	gtk_container_add(GTK_CONTAINER(b->tools), b->name);
	g_ptr_array_add(bars, b);
	return b;
}

static void set_tip(GtkWidget *w, const char *tip) {
	gtk_widget_set_tooltip_text(w, tip);
	atk_object_set_name(gtk_widget_get_accessible(w), tip);
}

void bar_button(Bar *b, const char *action, const char *icon, const char *tip, int on) {
	GtkWidget *w = gtk_button_new_from_icon_name(icon, GTK_ICON_SIZE_BUTTON);
	g_object_set_data_full(G_OBJECT(w), "action", g_strdup(action), g_free);
	gtk_widget_set_can_focus(w, FALSE);
	set_tip(w, tip);
	set_class(w, "on", on);
	if (!strcmp(action, "stop")) set_class(w, "stop", TRUE);
	if (!strcmp(action, "clipboard")) b->clip = w;
	g_signal_connect(w, "clicked", G_CALLBACK(on_click), NULL);
	gtk_container_add(GTK_CONTAINER(b->tools), w);
}

void bar_show(Bar *b) {
	gtk_widget_show_all(gtk_bin_get_child(GTK_BIN(b->window)));
	// Put it in its place before it appears.
	GtkRequisition size;
	gtk_widget_get_preferred_size(b->window, NULL, &size);
	gtk_window_move(GTK_WINDOW(b->window), b->area.x + (b->area.width - size.width) / 2, b->area.y);
	// Without these two, the bar often stopped repainting after its first
	// frame over a fullscreen window (seen with GNOME 51 and XWayland).
	gtk_widget_realize(b->window);
	gdk_x11_window_set_frame_sync_enabled(gtk_widget_get_window(b->window), FALSE);
	gtk_widget_show(b->window);
	set_open(b, TRUE);
	close_after(b, INTRO_MS);
}

static gboolean hide_status(gpointer data) {
	Bar *b = data;
	b->status_timer = 0;
	gtk_label_set_text(GTK_LABEL(b->name), b->title);
	set_class(b->name, "status", FALSE);
	return G_SOURCE_REMOVE;
}

typedef struct {
	int clipboard;
	char *tip, *status;
} Update;

static gboolean do_update(gpointer data) {
	Update *u = data;
	for (guint i = 0; i < bars->len; i++) {
		Bar *b = g_ptr_array_index(bars, i);
		if (b->clip) {
			set_class(b->clip, "on", u->clipboard);
			set_tip(b->clip, u->tip);
		}
		if (*u->status) {
			gtk_label_set_text(GTK_LABEL(b->name), u->status);
			set_class(b->name, "status", TRUE);
			set_open(b, TRUE);
			if (b->status_timer) g_source_remove(b->status_timer);
			b->status_timer = g_timeout_add(STATUS_MS, hide_status, b);
			close_after(b, STATUS_MS);
		}
	}
	free(u->tip);
	free(u->status);
	g_free(u);
	return G_SOURCE_REMOVE;
}

void bar_post_update(int clipboard, char *tip, char *status) {
	Update *u = g_new(Update, 1);
	*u = (Update){clipboard, tip, status};
	g_idle_add(do_update, u);
}

static gboolean do_quit(gpointer data) {
	gtk_main_quit();
	return G_SOURCE_REMOVE;
}

void bar_post_quit(void) { g_idle_add(do_quit, NULL); }
