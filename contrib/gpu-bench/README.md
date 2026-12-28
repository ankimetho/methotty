# Lohnt sich GL für MethoTTY?

**CPU-Renderer behalten.** Ein GL-Blit ersetzt weder Glyphenrasterung noch
Komposition. Der Vollupload kostet hier mehr als eine CPU-Farbkonvertierung.
Bei Cursorblinken ist ein kleiner Upload mit Scissor interessant, aber kein
Beleg für einen schnelleren Fensterpfad.

## Messung

Ryzen AI 7 350, Linux 7.0.0-48-generic, Go 1.26.8, GCC 15.2, GLES 3.2.
RTX 5060 Laptop (NVIDIA 595.112.07) und Radeon 860M (Mesa 26.2.4).
Median aus fünf Laufmittelwerten in **µs/Frame**, keine Einzelbild-Perzentile.

Go `BenchmarkFrame/Full`: **303,85 µs**, `BenchmarkFrame/Blink`: **8,88 µs**.
Der GL-Vollpfad kostet zusätzlich 55 % (Radeon) bzw. 111 % (RTX) der
CPU-Renderzeit. Selbst mit Scissor dauert der GL-Schritt beim Blinken
rund 3–5 Mal so lange wie die CPU-Zeichnung der Zeile.

| Arbeit | RTX | Radeon |
|---|---:|---:|
| CPU: RGBA → BGRX, ganzes Bild im RAM | 56,84 | 57,10 |
| GL: nur Vollbild zeichnen, Textur vorhanden | 16,23 | 59,78 |
| GL: Vollupload + Vollbild | 338,08 | 167,35 |
| GL: Zeilenupload + Vollbild | 31,12 | 78,78 |
| GL: Zeilenupload + nur Zeile zeichnen (Scissor) | 26,73 | 46,31 |

Der Go-Test `app/draw_test.go` misst mit `BenchmarkFrame` die **vorgelagerte**
CPU-Arbeit inklusive Komposition, aber `recordingWindow.Present` erfasst nur
Schadensrechtecke. Die C-Zeiten sind **zusätzlich**, nicht alternativ dazu.
`platform/wayland/wl.c` konvertiert wegen wechselnder SHM-Puffer auch bei
kleinem Schaden das ganze Bild. Die CPU-Zeile oben isoliert diese Schleife
in normalem RAM, nicht die tatsächliche Präsentation; die Spalten sind dort
zwei CPU-Läufe.

Das Test-Overlay exportiert die beiden echten Cursorzustände aus `drawingApp`
(Schriftgröße 15, halb mit kurzen Textzeilen gefüllt). Dieselben RGBA-Bilder
wechseln auch beim Vollupload: 960×540 = 2.073.600 Byte statt einer Textzeile
bei y=272 mit 960×20 = 76.800 Byte. Je GL-Fall: persistente RGBA8-Textur,
EGL-Pbuffer ohne Fenster, 100 Aufwärmframes, 5×1001 Frames, monotone Wandzeit
inklusive `glFinish` nach jedem Draw. Pixelvergleich per Readback außerhalb
der Messung. Kein Swap, Compositor, VSync oder Go/C-Übergang; die erzwungene
Synchronisation verhindert Pipelining. Takt und Systemlast können schwanken.

Der Abstand zum reinen Draw zeigt vor allem beim Vollbild hohe Transfer- und
Treiberkosten. Bei kleinen Updates zählt auch die gezeichnete Fläche.
Zuerst `Present` im echten Betrieb messen und ggf. Schaden je SHM-Puffer
nachführen. Erst bei teurem Textaufbau unter Scrolllast einen Glyphenatlas
mit GPU-seitiger Komposition testen; den misst dieser Versuch nicht.

## Reproduktion ab Repository-Wurzel

Benötigt die üblichen Go-Testvoraussetzungen sowie `cc`, `pkg-config`, EGL
und GLES-3-Header. Kein Einbau in die App. `GL_RENDERER` prüfen (kein llvmpipe);
Mesa kann beim Überspringen der NVIDIA-Karte DRI-Warnungen ausgeben.

```sh
set -e
d=$PWD/contrib/gpu-bench
t=$(mktemp -d "$d/run.XXXXXX")
trap 'rm -rf "$t"' EXIT
go test ./app -run '^$' -bench '^BenchmarkFrame$' -benchmem -count=5
printf '{"Replace":{"%s/app/gpu_export_test.go":"%s/frame_test.go.txt"}}\n' "$PWD" "$d" > "$t/overlay.json"
GPU_FRAMES="$t/frames" go test -overlay="$t/overlay.json" ./app -run '^TestExportGPUFrames$' -count=1
cc -O3 -std=c11 -Wall -Wextra "$d/bench.c" -o "$t/bench" $(pkg-config --cflags --libs egl glesv2)
EGL_PLATFORM=surfaceless "$t/bench" < "$t/frames"
__EGL_VENDOR_LIBRARY_FILENAMES=/usr/share/glvnd/egl_vendor.d/50_mesa.json \
  EGL_PLATFORM=surfaceless "$t/bench" < "$t/frames"
```
