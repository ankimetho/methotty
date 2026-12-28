# MethoTTY – Handbuch

Ein kleiner, nativer Linux-Terminalemulator in Go. Er enthält einen inkrementellen VT/ANSI-Parser, PTY-Anbindung, TrueColor, 256 Farben, Unicode und Font-Fallback, Scrollback, Tabs und Splits. Die Maus verhält sich wie bei PuTTY.

## Voraussetzungen

- Linux mit Wayland oder X11
- Go 1.26.8 oder neuer (siehe `go.mod`)
- C-Compiler sowie Entwicklerdateien für X11, Wayland und xkbcommon (`libx11-dev libwayland-dev libxkbcommon-dev` bei Debian/Ubuntu)

## Bauen und starten

```sh
go build -o methotty ./cmd/methotty
./methotty
# Backend manuell wählen:
./methotty -backend wayland
./methotty -backend x11
```

`auto` probiert bei gesetztem `WAYLAND_DISPLAY` zuerst Wayland und fällt ansonsten auf X11 zurück.

Alternativ baut `make` das Programm. `make install` installiert das Programm nach `~/.local/bin` sowie einen Menüeintrag und ein SVG-Symbol unter `~/.local/share`. Dazu muss `~/.local/bin` im Suchpfad der grafischen Sitzung stehen. `make uninstall` entfernt alle drei Dateien. Mit `PREFIX=/usr/local` lässt sich das Ziel ändern. `./methotty --version` zeigt die Build-Version an, ohne ein Fenster zu öffnen.

Unter Debian/Ubuntu erstellt `make deb VERSION=0.1.0` mit den Werkzeugen aus `dpkg-dev` ein Paket unter `dist/`. `make check-package` prüft die Installation in einem temporären Verzeichnis. Zum Bauen und Prüfen sind keine Root-Rechte nötig.

Ein anderes Programm kann nach den Optionen gestartet werden:

```sh
./methotty -font-size 17 -scrollback 20000 -- /bin/bash -l
```

Weitere Optionen: `-font /pfad/zur/font.ttf`, `-font-family "Fira Code"`, `-shell /bin/zsh` und `-dir /arbeitsverzeichnis`.

Neue Tabs und Splits übernehmen das lokale Arbeitsverzeichnis des Vordergrundprozesses im aktiven Pane, sofern es ermittelt werden kann. Ein explizites `-dir` oder `[shell] directory` hat Vorrang.

### Diagnose

`./methotty --debug` meldet beim Start das gewählte Backend und die Fenster- und Zellgröße. `--log-file /pfad/methotty.log` schreibt Diagnosemeldungen und Warnungen in eine Datei statt auf die Standardfehlerausgabe. Das Zielverzeichnis muss existieren.

Eingaben laufen pro Pane über eine Warteschlange mit höchstens 256 Aufträgen und insgesamt 16 MiB + 64 KiB einschließlich laufender Schreibvorgänge. Wenn das Zielprogramm nicht liest und dieser Puffer voll ist, lehnt MethoTTY weitere Eingaben ab und meldet die Größe, aber nicht den Inhalt, im Log. Beim Schließen werden ausstehende Eingaben verworfen.

## Konfiguration

MethoTTY hieß früher gterm. Gibt es `~/.config/methotty` noch nicht, nutzt MethoTTY ein vorhandenes `~/.config/gterm` weiter; für den Sitzungsordner unter `~/.local/state` gilt dasselbe. Wer die Ordner umbenennt, verliert einmalig das gespeicherte Layout, weil es am Pfad der INI hängt. Programme müssen statt `GTERM_SOCKET` jetzt `METHOTTY_SOCKET` lesen.

Beim Start liest MethoTTY `~/.config/methotty/config.ini`. Eine Vorlage liegt in `config.example.ini`. Ein alternativer Pfad kann mit `-config /pfad/config.ini` angegeben werden. Explizit gesetzte Kommandozeilenoptionen haben Vorrang vor der Datei.

```ini
[font]
family = JetBrains Mono
size = 15

[terminal]
columns = 80
rows = 24
scrollback = 10000

[shell]
program = /bin/bash
directory = /home/name
```

### Schrift und SSH

**Settings → Ligatures / text shaping** (`[font] ligatures = true`) aktiviert OpenType-Formung für zusammenhängende Zeichen derselben Schrift und Formatierung, z. B. `->` in Fira Code. Das Zellraster und der kopierte Text bleiben unverändert. Die Funktion ist optional und ersetzt keinen vollständigen bidirektionalen Zeilenumbruch. Ein begrenzter Cache hält häufig gezeichnete Zeichen unabhängig davon vor. Details und Grenzen: [Textdarstellung](../render/SHAPING.md).

**Settings → SSH connections** öffnet einen neuen Tab für einen ausgewählten Alias oder ein eingegebenes Ziel wie `user@host`. Die Liste zeigt einfache, konkrete `Host`-Einträge aus `~/.ssh/config` (erste 1 MiB), keine Muster oder eingebundenen Dateien. Auch nicht gelistete Aliasse lassen sich eingeben. Der lokal installierte OpenSSH-Client verarbeitet die eigentliche Konfiguration, die Hostschlüsselprüfung und die Anmeldung. MethoTTY startet dafür `ssh -- Ziel` ohne Shell und stellt beim Neustart keine SSH-Verbindung automatisch wieder her.

### Profile, Sitzungen und Transparenz

**Settings → Profiles** öffnet die Basisdatei oder ein Profil in einem neuen Fenster. **Copy saved settings as...** kopiert die zuletzt gespeicherte INI des aktuellen Fensters unter einem neuen Namen; vorhandene Dateien werden nicht überschrieben. Änderungen zuerst mit **Save as default** sichern.

```bash
./methotty -create-profile arbeit   # aktuelle INI kopieren, nicht überschreiben
./methotty -list-profiles
./methotty -profile arbeit -restore -opacity 0.9
```

Ein Profil ist eine **eigenständige** INI im Unterordner `profiles` neben der mit `-config` gewählten Datei, standardmäßig `~/.config/methotty/profiles/arbeit.ini`. Ohne Basisdatei entsteht ein Profil mit Standardwerten. Erlaubt sind Buchstaben, Ziffern, `-` und `_` (max. 80 Bytes). Nur die gewählte Datei wird geladen, beobachtet und über **Save as default** geändert. So können z. B. Schrift, Theme, Shell und Arbeitsverzeichnis je Profil unterschiedlich sein.

```ini
[window]
opacity = 0.9
background-only = true

[session]
restore = true
save-history = false
```

Unter **Settings → Window opacity** ändert sich die Deckkraft des gesamten Fensters einschließlich Text und Bildern (0,2 bis 1, Standard 1). Mit **Transparent background only** betrifft die Deckkraft stattdessen nur den Standardhintergrund, nicht die Schrift, explizite Hintergrundfarben, Bilder oder das Menü. X11 benötigt für Fenstertransparenz einen Compositor mit Unterstützung für `_NET_WM_WINDOW_OPACITY`, für reine Hintergrundtransparenz einen bereits beim Start aktiven Compositor und ein ARGB-Visual. Andernfalls bleibt der Hintergrund deckend. Die Kommandozeilenwerte `-opacity` und `-restore` überschreiben nur für diesen Start die entsprechenden Optionen.

**Restore layout on start** ist standardmäßig aus. Mit aktivierter Option das Fenster **als Ganzes schließen**: MethoTTY speichert Tab-Reihenfolge, eigene Namen, Splits, Größenverhältnisse, Fokus, Maximierung und verfügbare lokale Arbeitsverzeichnisse. Beim nächsten Start öffnen sich **neue Shells**, keine alten Prozesse. `-dir` hat Vorrang vor gespeicherten Pfaden. Laufende Befehle und Umgebungsvariablen werden nicht als Sitzungszustand gespeichert. Terminalinhalte bleiben standardmäßig ebenfalls außen vor. Wer den letzten Tab einzeln schließt, löscht das gespeicherte Layout. Ein expliziter Befehl wie `./methotty -- htop` liest und schreibt kein Layout.

**Save scrollback as plain text** benötigt die Layout-Wiederherstellung. **Achtung: Im Klartext gespeicherte Ausgaben können Zugangsdaten oder andere vertrauliche Informationen enthalten.** Gesichert werden nur zurückgescrollte Zeilen des Hauptbildschirms, maximal 1.000 pro Pane und zusammen 768 KiB vor JSON-Kodierung. Bei Überschreiten des Dateilimits von 1 MiB wird nur das Layout gespeichert. Beim Laden wird der Text nicht als Terminaleingabe ausgeführt. Abschalten löscht alte Dateien nicht sofort; bei Bedarf die Sitzungsdatei bei geschlossenem MethoTTY entfernen.

Die private JSON-Datei liegt in `$XDG_STATE_HOME/methotty/` (sonst `~/.local/state/methotty/`), getrennt nach absolutem INI-Pfad. Bei mehreren Fenstern desselben Profils zählt das zuletzt geschlossene Fenster. Maximal 32 Panes werden unterstützt. Mit `-restore=false` lässt sich die Wiederherstellung einmalig überspringen, ohne den gespeicherten Stand zu überschreiben.

### Automatisches Neuladen

Nach dem Speichern lädt MethoTTY die Datei automatisch neu, sobald sie bei zwei Prüfungen im Abstand von 250 ms unverändert ist. Das funktioniert auch, wenn der Editor die Datei ersetzt. Bei ungültigen Einstellungen oder einer nicht ladbaren Schrift bleiben die bisherigen Werte aktiv; der Fehler steht im Log. Eine gelöschte Datei setzt die laufende Sitzung nicht zurück.

Theme, Schrift, Maus, Links, Tastenkürzel und Scrollback-Limit gelten für alle geöffneten Tabs und Splits. **Ein kleineres Limit verwirft die ältesten Zeilen**, `0` deaktiviert den Verlauf. Shell und Startverzeichnis gelten erst für neue Sitzungen, `columns` und `rows` nur beim Programmstart. Kommandozeilenoptionen behalten Vorrang. Nicht gespeicherte Menüänderungen können durch erneutes Laden überschrieben werden.

### Farbschemata

Unter **Settings → Theme** wechselst du mit ←/→ zwischen `default`, `dracula`, `nord`, `gruvbox`, `solarized` (Dark) und `catppuccin` (Mocha). Die Vorschau gilt sofort. **Save as default** speichert die Auswahl. Einzelne Farben kannst du in der INI überschreiben:

```ini
[theme]
name = nord
bg = #151923
fg = #E5E9F0
selection = #434C5E
color1 = #FF7070
```

`color0` bis `color15` ändern die ANSI-Farben. Eigene Werte bleiben beim Wechsel des Basisschemas erhalten. Entferne die jeweiligen Zeilen, um wieder die Farben des Schemas zu verwenden. Explizite RGB-Farben der Programme bleiben unverändert.

## Maus (wie PuTTY)

Die Tastenbelegung ist im Settings-Menü unter **Mouse** umschaltbar, wie die PuTTY-Option „Action of mouse buttons“:

- **PuTTY (right pastes)** = PuTTYs Standard „Compromise“: Mitte erweitert, rechts fügt die Zwischenablage ein
- **xterm (middle pastes)**: rechts erweitert, Mitte fügt die PRIMARY-Auswahl ein

Im Standardmodus gilt:

- **Links ziehen:** Text markieren. Beim Loslassen landet die Auswahl in der Zwischenablage und in der PRIMARY-Auswahl. Ein einfacher Klick ohne Ziehen markiert nichts und lässt die Zwischenablage unverändert.
- **Doppelklick / Dreifachklick:** Wort / ganze Zeile markieren. Zieht man danach weiter, wächst die Auswahl wortweise bzw. zeilenweise. Umgebrochene Zeilen zählen als eine Zeile.
- **Alt + links ziehen:** rechteckigen Block markieren
- **Mittlere Taste:** bestehende Auswahl bis zur Mausposition erweitern
- **Rechte Taste:** Zwischenablage einfügen
- **Umschalt + Maus:** umgeht das Maus-Reporting von Programmen wie vim, htop oder tmux, damit Markieren und Einfügen auch dort funktionieren. Abschaltbar im Menü unter **Shift overrides app mouse**.
- **Strg + Klick:** öffnet den Link unter der Maus, siehe [Links](#links)
- **Ziehen über den Rand:** scrollt den Bereich mit
- **Mausrad:** Scrollback durchgehen

Die Auswahl bleibt bestehen, wenn neue Ausgabe kommt.

Bei geänderter Spaltenzahl bricht MethoTTY automatisch umgebrochenen Text auf dem Hauptbildschirm und im Scrollback neu um (Reflow). Explizite Zeilenumbrüche bleiben erhalten. Das Scrollback-Limit zählt Bildschirmzeilen: Bei schmaleren Fenstern können deshalb alte Zeilen entfallen. Der alternative Bildschirm von Vollbildprogrammen bleibt ein festes Raster.

## Links

Links werden unterstrichen, sobald die Maus darüber steht, und mit **Strg + Klick** geöffnet. MethoTTY erkennt:

- Hyperlinks, die Programme per OSC 8 ausgeben, etwa `ls --hyperlink=auto`
- URLs im Text mit `http://`, `https://`, `ftp://`, `file://`, `mailto:` sowie `www.`, auch über umgebrochene Zeilen hinweg
- absolute Pfade, `~/`-Pfade und relative Pfade wie `src/main.go`, `./run.sh` oder `README.md`, auch mit Zeilenangabe wie in Compiler-Ausgaben (`main.go:12:5`)

Satzzeichen am Ende werden abgeschnitten, Klammern bleiben erhalten, wenn sie zum Link gehören.

**Pfade** gelten nur als Link, wenn die Datei existiert. MethoTTY prüft das im Hintergrund, damit langsame Netzlaufwerke das Fenster nicht blockieren. Deshalb erscheint die Unterstreichung bei Pfaden einen Moment später. Relative Pfade sucht MethoTTY in dieser Reihenfolge:

1. im Verzeichnis, das die Shell für diese Ausgabezeile gemeldet hat (OSC 7). Das stimmt auch nach einem späteren `cd`.
2. im aktuellen Verzeichnis des Programms, das gerade im Vordergrund läuft

Hat die Shell einen fremden Hostnamen gemeldet, etwa nach `ssh`, öffnet MethoTTY für diese Zeilen keine Pfade.

Damit bash ihr Verzeichnis meldet, in `~/.bashrc` eintragen:

```sh
. /pfad/zu/methotty/contrib/methotty-osc7.bash
```

Ohne diese Zeile gilt nur Schritt 2. Einschränkung: Bei `cd foo && ls` in einer Zeile meldet die Shell `foo` erst beim nächsten Prompt. Schritt 1 sucht dann zuerst im alten Verzeichnis, Schritt 2 findet die Datei trotzdem, solange du noch in `foo` bist.

**Sicherheit:** Geöffnet werden nur die Schemata http, https, ftp, file und mailto, und `file://`-Links nur für den eigenen Rechner. Andere Schemata aus OSC-8-Links ignoriert MethoTTY, damit Ausgaben etwa von einem entfernten Host keine beliebigen URL-Handler starten. Befehle werden ohne Shell gestartet, eingesetzte Pfade und URLs können also keine Befehle einschleusen.

### Bildvorschau

Bleibt die Maus kurz auf dem Namen einer Bilddatei stehen, etwa in der Ausgabe von `ls`, erscheint neben dem Zeiger ein Popup mit einer Vorschau, dem Dateinamen und der Originalgröße. Unterstützt werden PNG, JPEG, GIF, WebP, BMP und TIFF. Die Vorschau verschwindet, sobald die Maus den Namen verlässt, du klickst oder tippst.

Die Datei wird über dieselbe Pfaderkennung gefunden wie Links, relative Namen also im Verzeichnis der Shell. Das Bild lädt erst nach einer Viertelsekunde Ruhe und im Hintergrund, damit ein Streifen über ein Verzeichnis voller Fotos nicht jedes Bild dekodiert. Dateien über 64 MB oder 25 Megapixel zeigt MethoTTY nicht an. Dateinamen mit Leerzeichen erkennt MethoTTY noch nicht.

Abschaltbar im Menü unter **Links... > Image preview on hover** oder in der INI mit `image-preview = false`. Die Vorschau hängt nur an der Pfaderkennung, nicht an der Einstellung für das Öffnen von Links.

### Link-Einstellungen

Im Settings-Menü unter **Links...**:

- **Open links:** Strg+Klick, Klick oder aus. Bei „Klick“ öffnet ein einfacher Klick ohne Ziehen den Link; Ziehen markiert weiterhin, Strg+Klick funktioniert zusätzlich.
- **Underline:** beim Überfahren, nur beim Überfahren mit gedrückter Strg-Taste, oder nie. Bei „mit Strg“ erscheint die Unterstreichung erst, wenn du die Maus mit gedrückter Strg-Taste bewegst.
- **Web and mail URLs**, **Program hyperlinks (OSC 8)**, **Absolute and ~/ paths**, **Relative paths:** einzeln an/aus
- **Image preview on hover:** Bildvorschau an/aus

Die Programme zum Öffnen stehen nur in der INI unter `[links]`, das Menü zeigt sie an:

```ini
[links]
file-command = code -g {path}:{line}:{col}
url-command = firefox --new-tab {url}
```

Platzhalter sind `{path}`, `{line}`, `{col}` und `{url}`. Fehlt die Zeilenangabe, wird 1 eingesetzt. Ohne Platzhalter hängt MethoTTY das Ziel an. Ohne Eintrag nutzt MethoTTY `xdg-open`.

## Bilder

MethoTTY unterstützt drei Grafikprotokolle:

- **Sixel**, z. B. `img2sixel bild.png`, `magick bild.png sixel:-`, `chafa -f sixel bild.png`, gnuplot oder matplotlib
- **iTerm2-Inline-Bilder**, z. B. `imgcat bild.png`, `chafa -f iterm bild.png` oder `timg -pi bild.png`. Unterstützt werden PNG, JPEG, GIF (erstes Bild), WebP, BMP und TIFF sowie die Angaben `width`/`height` in Zellen, `px` oder `%`.
- **Kitty Graphics (Teilumfang):** direkte Base64-Übertragung (`t=d`) von PNG, RGB und RGBA, auch in mehreren Blöcken. Unterstützt werden Abfragen, Übertragen, Platzieren und Löschen. Keine Dateiübertragung per Pfad, kein Shared Memory und keine Animationen. Beispiel für einen roten Block:

  ```bash
  printf '\033_Ga=T,f=24,s=1,v=1,c=4,r=2,q=2;/wAA\033\\'
  ```

Ein Bild beginnt an der Cursorposition und scrollt mit dem Text, auch in den Scrollback. `clear` oder ein Löschbefehl über dem Bild entfernt es, Text darüber wird darüber gezeichnet. Ändert sich die Schriftgröße, wird das Bild mitskaliert. Vollbildprogramme wie vim oder less zeigen nur ihre eigenen Bilder; die Bilder der Shell erscheinen danach wieder.

MethoTTY meldet Programmen, dass es Sixel kann, und nennt auf Nachfrage die Zellgröße in Pixeln. `chafa` und `yazi` erkennen Sixel deshalb oft selbst. Sonst das Format angeben, etwa `chafa -f sixel`.

**Grenzen:** höchstens 25 Megapixel pro Bild (geprüft vor dem Dekodieren) und 256 MB Bilddaten pro Pane, ältere Bilder werden dann zuerst entfernt. Die Dekodierung läuft im Hintergrund, pro Pane in Empfangsreihenfolge und mit höchstens zwei parallelen Dekodierungen pro Fenster. Text nach einem Bild wartet, bis dessen Position feststeht. Sind bereits 4 MiB Folgeausgabe gepuffert, kann MethoTTY auf die Dekodierung warten.

## Scrollback-Suche

**Strg+Umschalt+F** durchsucht den Verlauf und den sichtbaren Bildschirm des aktiven Panes während der Eingabe. Die Leiste zeigt die Position und die Anzahl der Treffer. Die Suche beginnt beim neuesten Treffer und berücksichtigt automatische Zeilenumbrüche, aber keine harten Zeilenwechsel.

- **Enter / F3**: nächster Treffer, mit **Umschalt** zurück
- **Strg+R**: reguläre Ausdrücke ein-/ausschalten, z. B. `(?i)error|warn` für eine Suche ohne Beachtung der Groß-/Kleinschreibung
- **Strg+V / Umschalt+Einfg**: erste Zeile der Zwischenablage als Suchtext einfügen
- **Strg+U**: Suchfeld leeren, **Esc**: Suche schließen

## Bedienung

**Settings** rechts in der Tableiste, **Strg+Umschalt+S** oder ein Rechtsklick auf die Tableiste öffnet das Menü. Mit Tab oder ↑/↓ wechselst du die Zeile, mit ←/→ änderst du Schriftart, Schriftgröße, Theme, Mausbelegung und Shift-Override. Änderungen sind sofort sichtbar. **Save as default** speichert sie in der aktiven INI-Datei; ohne Speichern gelten sie nur für das laufende Fenster.

**Keyboard shortcuts...** öffnet die Liste aller Kürzel:

- **Enter** oder Klick: neues Kürzel aufzeichnen (Esc bricht ab). Buchstaben und Zeichen brauchen Strg, Alt oder Super. Ist das Kürzel schon vergeben, wechselt es zur neuen Aktion.
- **Entf:** Standard wiederherstellen
- **Rücktaste:** Kürzel entfernen
- **Esc:** zurück zur Hauptseite

In der INI stehen geänderte Kürzel unter `[shortcuts]`, siehe `config.example.ini`.

**F1** oder **Strg+Umschalt+H** öffnet die Übersicht mit den aktuellen Belegungen. Sie ist auch über das Settings-Menü erreichbar.

Standardbelegung:

- **Strg+Umschalt+C/V:** Auswahl kopieren / Zwischenablage einfügen
- **Umschalt+Einfg:** einfügen
- **Strg+Plus/Minus:** Schriftgröße ändern
- **Strg+0:** Schriftgröße vom Start oder vom letzten Speichern wiederherstellen
- **Strg+Umschalt+T:** neuen Tab öffnen
- **Strg+Umschalt+W:** aktiven Pane schließen (letzter Pane schließt den Tab)
- **Strg+Umschalt+Q:** aktiven Tab mit allen Panes schließen
- **Strg+Tab / Strg+Umschalt+Tab:** nächster / vorheriger Tab
- **Strg+Umschalt+E:** vertikal teilen (Panes nebeneinander)
- **Strg+Umschalt+O:** horizontal teilen (Panes untereinander)
- **Strg+Alt+Pfeile:** aktiven Pane wechseln
- **Strg+Umschalt+Z:** aktiven Pane maximieren oder die ursprüngliche Aufteilung wiederherstellen. Verdeckte Sitzungen laufen weiter. Beim Pane-Wechsel wandert die Maximierung mit.
- **Strg+Umschalt+F:** Scrollback durchsuchen
- **Divider ziehen:** Größe benachbarter Panes ändern
- **Klick auf einen Tab:** Tab aktivieren, mit gedrückter linker Maustaste verschieben
- **Doppelklick auf einen Tab:** Namen eingeben, mit Enter bestätigen oder Esc abbrechen. Ein leerer Name stellt den automatischen Titel wieder her.
- **Umschalt+Bild hoch/runter:** seitenweise scrollen

## Steuerung durch Programme

Programme, die in MethoTTY laufen, finden in `$METHOTTY_SOCKET` einen Unix-Socket. Darüber können sie
einen Tab mit einem Befehl öffnen oder einen gleichnamigen Tab wieder nach vorn holen
(etwa ein Projekt-Starter, der pro Projekt eigene Tabs anlegt).

- Der Socket liegt unter `$XDG_RUNTIME_DIR/methotty/<pid>.sock` (Ordner 0700, Socket 0600) und nimmt
  nur Verbindungen desselben Benutzers an (`SO_PEERCRED`). Ohne `XDG_RUNTIME_DIR` gibt es keinen Socket.
- Pro Verbindung eine JSON-Zeile als Anfrage, eine JSON-Zeile als Antwort, Zeitlimit 5 s,
  Anfrage höchstens 64 KiB:
  ```json
  {"version":1,"action":"open-tab","name":"projekt · claude","dir":"/home/…/projekt","command":["claude"],"reuse":true}
  {"ok":true,"existing":false}
  ```
  `reuse: true` holt einen Tab mit genau diesem Namen nach vorn, statt einen neuen zu starten.
- Der Befehl läuft ohne Shell direkt im Tab; endet er, schließt sich der Tab. Solche Tabs werden
  nicht in der Sitzung gespeichert, damit nach einem Neustart kein gleichnamiger Shell-Tab entsteht.
- Höchstens 64 Tabs; ein innerer MethoTTY gibt seinen eigenen Socket weiter, nie den des äußeren.

## Tests

```sh
make test      # alle Go-Tests
make check     # gofmt, go vet, Race Detector und Testabdeckung
make bench     # VT-Durchsatz, Scrollback-Resize und Frame-Komposition
```

Der optionale [GPU-Vergleich](../contrib/gpu-bench/README.md) misst, was eine Übertragung der CPU-Frames in eine OpenGL-Textur zusätzlich kosten würde. Er benötigt keine Änderung am MethoTTY-Build. MethoTTY verwendet weiterhin den CPU-Renderer.

`BenchmarkTerminalReflow` misst einen vollständigen Neuumbruch von 5.000 langen Textzeilen bei 120 → 100 → 120 Spalten. Der Neuumbruch läuft synchron und kann bei langem Verlauf spürbar sein. `BenchmarkScrollbackResize` misst dagegen nur die Breitenänderung des zugrunde liegenden Rings bei 10.000 gespeicherten Zeilen, wahlweise mit Zugriff auf 40 sichtbare Zeilen. `BenchmarkFrame` vergleicht vollständiges Zeichnen und Cursorblinken ohne die Übertragung an das Fenster-Backend. Die GitHub-Actions-Pipeline baut zusätzlich das Programm und startet es unter Xvfb.
