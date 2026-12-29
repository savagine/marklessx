<p align="center"><img src="internal/webui/static/icon.svg" width="72" alt=""></p>
<h1 align="center">MarklessX</h1>
<p align="center">Descubre y elimina los datos ocultos de tus archivos: ubicación, números de serie, autores, prompts de IA, manifiestos C2PA y texto invisible.</p>
<p align="center"><a href="README.md">English</a> · <a href="docs/usage.md">Uso</a> · <a href="docs/api.md">API</a> · <a href="docs/formats.md">Formatos</a> · <a href="docs/comparison.md">Comparativa</a></p>

MarklessX es un único programa sin dependencias. Funciona con fotos, vídeo, audio, PDF, Office, libros electrónicos, páginas web y texto, y nada sale de tu equipo. La interfaz está en español e inglés.

```console
$ marklessx foto.jpg
foto.jpg  jpeg · 1.0 KB
  alta   Número de serie o identificador único
         APP1 EXIF · BodySerialNumber: SN123456
  alta   Ubicación
         APP1 EXIF · 40.44611N, 3.68333W
  …

$ marklessx clean foto.jpg
  Limpio y verificado: 1.0 KB → 829 B  foto.clean.jpg
```

- **No recodifica nada.** Quita los metadatos del contenedor y copia el contenido tal cual. Los píxeles, fotogramas y muestras decodificados son idénticos.
- **Comprueba cada resultado.** Vuelve a inspeccionar la copia antes de escribirla. Si queda algo, o una parte del archivo no se pudo leer, te avisa.
- **Lee lo que elimina.** Descifra prompts, mensajes ocultos y manifiestos C2PA, y verifica sus firmas y hashes de forma nativa.
- **Aguanta archivos enormes.** Limpia un vídeo de 1 GB con unos 13 MB de memoria.

## Instalación

Linux, macOS y BSD:

```sh
curl -fsSL https://raw.githubusercontent.com/savagine/marklessx/main/scripts/install.sh | sh
```

Windows (PowerShell):

```powershell
irm https://raw.githubusercontent.com/savagine/marklessx/main/scripts/install.ps1 | iex
```

Con Go 1.24 o posterior: `go install github.com/savagine/marklessx/cmd/marklessx@latest`. Con Docker: `docker run --rm -v "$PWD:/work" ghcr.io/savagine/marklessx inspect .`. Hay binarios para 18 plataformas en [releases](https://github.com/savagine/marklessx/releases).

## Formas de usarlo

| | |
| --- | --- |
| **Terminal** | `marklessx inspect`, `clean`, `check`, `verify`, `compare`, con tuberías, carpetas y salida JSON |
| **Página web** | [savagine.github.io/marklessx](https://savagine.github.io/marklessx/) ejecuta el motor en tu navegador con WebAssembly. Sin subir nada y sin conexión |
| **Servidor local** | `marklessx serve` abre la misma página y una [API HTTP](docs/api.md), con HTTPS si quieres |
| **GitHub Action** | Detiene la compilación si hay marcas, con anotaciones y SARIF |
| **Hook de Git** | `marklessx hook install`, o mediante [pre-commit](docs/usage.md#pre-commit) |
| **Vigilar una carpeta** | `marklessx watch entrada -o limpio` |
| **Asistentes de IA** | `marklessx mcp` es un [servidor MCP](docs/usage.md#mcp) |
| **Biblioteca Go** | `import "github.com/savagine/marklessx"` |
| **JavaScript** | El paquete [`marklessx`](npm/README.md) para Node.js y navegadores |

## Lo que no hace

**No elimina marcas de agua que estén dentro de los píxeles, el sonido o la redacción.** SynthID y similares forman parte del contenido, sobreviven a la limpieza de metadatos y solo se leen con fiabilidad usando el detector de su dueño. MarklessX avisa de las que reconoce (`--deep`) y de las que declara un manifiesto C2PA, y no las toca. Las herramientas que prometen romperlas cambiando los bits bajos solo estropean la imagen.

Por eso, un archivo limpio no demuestra que algo lo hiciera una persona, y que `inspect` no encuentre nada no significa que no haya IA.

Otros límites:

- Los RAW de cámara conservan el modelo y las notas del fabricante, que pueden incluir un número de serie, porque los reveladores los necesitan.
- Los fotogramas de audio comprimido pueden contener el nombre del codificador, como `Lavc`.
- La comprobación C2PA cubre la integridad: muestra quién firma, pero no lo coteja con una lista de confianza.
- Los PDF cifrados se rechazan.
- Los logotipos y marcas visibles quedan fuera del alcance.

## Uso responsable

Quitar tu ubicación y el número de serie antes de publicar una foto es buena práctica. Quitar una etiqueta de IA para hacer pasar un contenido por otra cosa no lo es, y puede incumplir la ley o las normas de una plataforma. Tú respondes de los avisos que tu trabajo necesite.

Para borrar los datos privados y conservar el aviso, usa `--keep c2pa` o `--disclose ai`, que escribe una etiqueta estándar mínima y nada más.

## Licencia

[MIT](LICENSE)
