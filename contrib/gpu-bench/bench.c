#define _POSIX_C_SOURCE 200809L
#include <EGL/egl.h>
#include <GLES3/gl3.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

#define CHECK(x) do { if (!(x)) { fprintf(stderr, "failed: %s (EGL %#x)\n", #x, eglGetError()); exit(1); } } while (0)

static GLuint shader(GLenum type, const char *src) {
    GLuint s = glCreateShader(type);
    glShaderSource(s, 1, &src, NULL);
    glCompileShader(s);
    GLint ok;
    glGetShaderiv(s, GL_COMPILE_STATUS, &ok);
    CHECK(ok);
    return s;
}

static double now(void) {
    struct timespec t;
    CHECK(clock_gettime(CLOCK_MONOTONIC, &t) == 0);
    return t.tv_sec + t.tv_nsec * 1e-9;
}

// Same channel conversion as wl_window_present, but into ordinary RAM.
static void convert(unsigned char *restrict dst, const unsigned char *restrict src, size_t n) {
    for (size_t i = 0; i < n; i += 4) {
        dst[i] = src[i+2];
        dst[i+1] = src[i+1];
        dst[i+2] = src[i];
        dst[i+3] = 255;
    }
    // Keep each store pass observable even with inlining.
    __asm__ volatile ("" : : "r"(dst) : "memory");
}

int main(void) {
    int w, h, y, rows;
    CHECK(scanf("%d%d%d%d", &w, &h, &y, &rows) == 4 && getchar() == '\n');
    CHECK(w > 0 && w <= 8192 && h > 0 && h <= 8192 && y >= 0 && rows > 0 && y <= h-rows);
    size_t bytes = (size_t)w*h*4;
    unsigned char *frames = malloc(2*bytes), *out = malloc(bytes);
    CHECK(frames && out && fread(frames, bytes, 2, stdin) == 2);
    CHECK(memcmp(frames, frames + bytes, bytes) != 0);
    printf("%dx%d, dirty y=%d height=%d\n", w, h, y, rows);

    EGLDisplay d = eglGetDisplay(EGL_DEFAULT_DISPLAY);
    CHECK(eglInitialize(d, NULL, NULL));
    const EGLint attrs[] = {EGL_SURFACE_TYPE, EGL_PBUFFER_BIT, EGL_RENDERABLE_TYPE, EGL_OPENGL_ES3_BIT,
        EGL_RED_SIZE, 8, EGL_GREEN_SIZE, 8, EGL_BLUE_SIZE, 8, EGL_ALPHA_SIZE, 8, EGL_SAMPLES, 0, EGL_NONE};
    EGLConfig cfg;
    EGLint count;
    CHECK(eglChooseConfig(d, attrs, &cfg, 1, &count) && count == 1);
    const EGLint size[] = {EGL_WIDTH, w, EGL_HEIGHT, h, EGL_NONE};
    EGLSurface surface = eglCreatePbufferSurface(d, cfg, size);
    const EGLint ctx[] = {EGL_CONTEXT_CLIENT_VERSION, 3, EGL_NONE};
    EGLContext c = eglCreateContext(d, cfg, EGL_NO_CONTEXT, ctx);
    CHECK(surface && c && eglMakeCurrent(d, surface, surface, c));
    printf("%s / %s\n", glGetString(GL_RENDERER), glGetString(GL_VERSION));

    GLuint p = glCreateProgram();
    glAttachShader(p, shader(GL_VERTEX_SHADER, "#version 300 es\n"
        "void main(){ vec2 v=vec2((gl_VertexID<<1)&2, gl_VertexID&2); gl_Position=vec4(v*2.-1.,0.,1.); }"));
    glAttachShader(p, shader(GL_FRAGMENT_SHADER, "#version 300 es\n"
        "precision highp float; uniform highp sampler2D tex; out vec4 color;"
        "void main(){ color=texelFetch(tex,ivec2(gl_FragCoord.xy),0); }"));
    glLinkProgram(p);
    GLint ok;
    glGetProgramiv(p, GL_LINK_STATUS, &ok);
    CHECK(ok);
    glUseProgram(p);
    glDisable(GL_DITHER);
    GLuint tex;
    glGenTextures(1, &tex);
    glBindTexture(GL_TEXTURE_2D, tex);
    glTexStorage2D(GL_TEXTURE_2D, 1, GL_RGBA8, w, h);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_NEAREST);
    glTexSubImage2D(GL_TEXTURE_2D, 0, 0, 0, w, h, GL_RGBA, GL_UNSIGNED_BYTE, frames);
    glScissor(0, y, w, rows);
    CHECK(glGetError() == GL_NO_ERROR);

    // Odd batch length alternates the expected readback even for scissored draws.
    enum { CPU, DRAW, FULL, DIRTY, SCISSOR, RUNS = 1001 };
    const char *names[] = {"CPU convert", "draw only", "full", "dirty", "dirty+scissor"};
    for (int mode = CPU; mode <= SCISSOR; mode++) {
        int top = mode >= DIRTY ? y : 0, height = mode >= DIRTY ? rows : h;
        if (mode == SCISSOR) glEnable(GL_SCISSOR_TEST);
        printf("%-15s us/frame:", names[mode]);
        int state = 1;
        for (int batch = 0; batch <= 5; batch++) {
            double start = now();
            for (int i = 0; i < (batch ? RUNS : 100); i++) {
                state ^= 1;
                const unsigned char *src = frames + state*bytes;
                if (mode == CPU) {
                    convert(out, src, bytes);
                    continue;
                }
                if (mode != DRAW)
                    glTexSubImage2D(GL_TEXTURE_2D, 0, 0, top, w, height, GL_RGBA, GL_UNSIGNED_BYTE, src + top*w*4);
                glDrawArrays(GL_TRIANGLES, 0, 3);
                glFinish();
            }
            double elapsed = now() - start;
            if (batch) printf(" %8.2f", elapsed*1e6/RUNS);
            if (mode != CPU) {
                glReadPixels(0, 0, w, h, GL_RGBA, GL_UNSIGNED_BYTE, out);
                CHECK(glGetError() == GL_NO_ERROR);
                CHECK(memcmp(out, frames + (mode == DRAW ? 0 : state*bytes), bytes) == 0);
            }
        }
        puts("");
    }
    eglMakeCurrent(d, EGL_NO_SURFACE, EGL_NO_SURFACE, EGL_NO_CONTEXT);
    eglDestroyContext(d, c);
    eglDestroySurface(d, surface);
    eglTerminate(d);
    free(out);
    free(frames);
}
