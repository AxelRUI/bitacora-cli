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

## Integración con Claude Code (hook SessionStart)

El MCP depende de que el agente decida consultarlo. El hook `SessionStart`
inyecta el contexto: las reglas que siempre aplican y un índice por
palabra clave (tags) al abrir la sesión, así el agente sabe qué reglas existen y lee solo
las que encajan con su tarea:

```sh
bita hook install     # añade el hook a .claude/settings.json del proyecto
```

Las reglas marcadas `critical: true` se inyectan completas; del resto va el
índice. El texto tiene un tope configurable (`--max-chars`, por defecto 8000;
las críticas usan hasta el 70 %); si no cabe, se recortan entradas y se avisa. Si no hay
paquete o algo falla, el hook no imprime nada y no interrumpe el arranque.
Con `BITA_TOKEN` solo se incluyen las capas del token.

En Windows el comando debe poder ejecutarse desde el shell de Claude Code: si
`bita` no está en el PATH, registra la ruta completa:

```powershell
bita hook install --command "C:/tools/bita.exe hook session-start"
```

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
