# Bitácora

`bita` versiona el contexto organizacional de un proyecto (reglas de negocio,
decisiones técnicas, arquitectura y convenciones) y se lo sirve a los agentes
de desarrollo por API y MCP, fijado a una versión.

## Instalación

Linux y macOS (amd64 y arm64):

```sh
curl -fsSL https://raw.githubusercontent.com/MothyLag/bitacora-cli/main/install.sh | sh
```

El instalador descarga el binario de la última release, verifica su SHA-256 e
instala `bita` en `~/.local/bin` (sin sudo). Opciones:

```sh
# una versión concreta y otro directorio
curl -fsSL https://raw.githubusercontent.com/MothyLag/bitacora-cli/main/install.sh | sh -s -- --version v0.1.0 --dir /usr/local/bin
```

También acepta las variables `BITA_VERSION` y `BITA_INSTALL_DIR`. Para
actualizar, vuelve a ejecutarlo.

En Windows (PowerShell), de forma nativa, sin WSL:

```powershell
irm https://raw.githubusercontent.com/MothyLag/bitacora-cli/main/install.ps1 | iex
```

Instala `bita.exe` en `%LOCALAPPDATA%\Programs\bita`, verifica el SHA-256 y lo
añade al PATH del usuario. Para elegir versión o carpeta, descarga
`install.ps1` y ejecútalo con `-Version vX.Y.Z -Dir <ruta>`. Bita abre el
editor con `$env:EDITOR` (por ejemplo `notepad` o `code --wait`).

Requisito: `git` instalado (bita lo usa para versionar el paquete).

Desde el código fuente (Go 1.27+):

```sh
go install github.com/mothylag/bitacora-cli/cmd/bita@latest
```

## Primeros pasos

```sh
bita init                    # crea el paquete en .bitacora/
bita new arquitectura        # crea una entrada
bita check                   # valida y busca conflictos semánticos
bita propose -m "..."        # propone los cambios
bita approve                 # aprueba y publica una versión
bita mcp                     # servidor MCP para tu agente
```

`bita --help` lista todos los comandos.

Para ver qué contexto recibió un agente: `bita session list` muestra las
sesiones (más recientes primero, con consultas y entradas leídas) y
`bita session show [id]` el detalle de una; sin id, la última.
## Palabras clave (tags)

Los tags son el índice por el que un agente decide qué entradas leer.
`bita tags suggest` propone tags para las entradas que no tienen, reutilizando
los que el paquete ya usa; con `--apply` los escribe como cambio local (se
envían con `bita propose`). Envía el contenido de las entradas a un proveedor:
la API de Claude por defecto (`ANTHROPIC_API_KEY` o `ant auth login`), o un
programa tuyo con `review.tagsCommand` en `.bitacora/settings.json`, por
ejemplo la CLI `claude` con tu login de Claude Code (sin clave de API):

```json
{"review": {"tagsCommand": ["pwsh", "-NoProfile", "-File", "examples/tags-with-claude-code.ps1"]}}
```

Esas preferencias suelen ser personales (una ruta de tu equipo, tu modelo), así
que mejor guárdalas en tu configuración, fuera del paquete, con `bita config`;
un valor ahí gana al de `settings.json`:

```sh
bita config set tags.model haiku
bita config set tags.command pwsh -NoProfile -File C:/tools/tags.ps1
bita config list
```

Con un `tags.command`, el modelo se pasa al programa en la variable
`BITA_TAGS_MODEL` (que a su vez gana a la configuración).

## Abrir las entradas en tu editor

```sh
bita list              # entradas vigentes, con paginado; ↑↓ mueven, ←→ cambian de página, Enter abre
bita open <id>         # abre una entrada (basta un prefijo único del id)
bita editor set        # elige el editor: VS Code, Obsidian, $EDITOR o el predeterminado del sistema
```

La primera vez que abres algo, bita pregunta con qué editor y lo recuerda en tu
configuración personal (`bita config`). Obsidian solo abre archivos dentro de un
vault registrado y ignora las carpetas que empiezan por punto, como `.bitacora`.

## Publicar una versión

Las releases las genera GitHub Actions al subir un tag `vX.Y.Z`:

```sh
git tag v0.1.0
git push origin v0.1.0
```

El workflow (`.github/workflows/release.yml`) corre las pruebas, compila los
binarios con `scripts/build-release.sh` y publica la release con
`checksums.txt`, que es lo que descarga `install.sh`.

## Licencia

[Apache-2.0](LICENSE). Puedes usar, modificar y redistribuir bita (también en
forks y productos propios) conservando el aviso de copyright de
[NOTICE](NOTICE) e indicando los cambios que hagas.
