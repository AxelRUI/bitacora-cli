# Guía para agentes: paquete de contexto `bitacora-cli`

Este archivo lo generó `bita init`. Está dirigido a agentes de desarrollo
(LLMs) y explica cómo leer y llenar el contexto del proyecto que vive en
`.bitacora/context/`. Puedes editarlo; `bita init` no lo sobrescribe.

## Qué es este paquete

Bitácora guarda el contexto organizacional del proyecto (reglas de negocio,
decisiones técnicas, arquitectura y convenciones) como **entradas** versionadas.
Cada entrada es un archivo Markdown con frontmatter dentro de la carpeta de su
sección. Antes de cambiar código, consulta las entradas vigentes de las
secciones relevantes; cuando descubras o decidas algo que otro agente o persona
necesitaría saber, regístralo como entrada.

## Secciones

| Sección | Carpeta | Prefijo de ID | Qué va aquí |
|---|---|---|---|
| `logica-negocio` | `.bitacora/context/logica-negocio/` | `bus` | Reglas del dominio: entidades, estados, validaciones, cálculos y flujos que el sistema debe cumplir. |
| `decisiones-tecnicas` | `.bitacora/context/decisiones-tecnicas/` | `tech` | Elecciones técnicas y su porqué: lenguaje, frameworks, librerías, almacenamiento, pruebas, despliegue. |
| `arquitectura` | `.bitacora/context/arquitectura/` | `arch` | Estructura del sistema: componentes, responsabilidades, dependencias, integraciones y flujo de datos. |
| `convenciones` | `.bitacora/context/convenciones/` | `conv` | Cómo se escribe el código aquí: estructura, nombrado, errores, logging, pruebas, commits. |

Capas de visibilidad (`layer`): `publica`, `socios`, `interna`.
Si dudas, usa la más restrictiva (`interna`).

## Formato de una entrada

Archivo: `.bitacora/context/<sección>/<id>.md`

```markdown
---
id: bus-01JD8K3Q7ZB4M2N6P9R5S1T0VW
section: logica-negocio
status: active
layer: interna
supersedes: []
scope: [ruta/del/modulo]
tags: [etiqueta]
author: agente
---
# Título corto y afirmativo

**Contexto.** Por qué existe esta entrada: el problema o la situación.

**Contenido.** La regla, decisión, estructura o convención, en concreto.

**Consecuencias.** Qué implica para quien escribe código (qué hacer y qué no).

**Referencias.** Archivos, funciones o enlaces que la respaldan
(p. ej. `internal/pagos/cobro.go`).
```

Campos:

- `id`: prefijo de la sección + `-` + identificador único en mayúsculas
  (p. ej. un ULID). Debe coincidir con el nombre del archivo y no reutilizarse.
- `section`: una de las secciones de la tabla; debe coincidir con la carpeta.
- `status`: `active` (vigente) o `superseded` (reemplazada).
- `layer`: una de las capas de arriba.
- `supersedes`: IDs de entradas que esta reemplaza (vacío si ninguna).
- `scope`: rutas, módulos o servicios a los que aplica.
- `tags`: palabras clave para buscarla.
- `author`: quién la escribió (`agente` si la redactas tú sin indicación).
- `critical` (opcional): `true` solo para reglas que **siempre** aplican y que
  todo agente debe ver sin pedirlas; aparecen al inicio del índice de cada
  sesión. Úsalo con moderación (pocas por paquete) para que el índice siga
  siendo breve.

El título (`# …`) es lo que los agentes ven en el índice para decidir si leen
la entrada: hazlo específico y afirmativo.

## Reglas al escribir

1. **Una idea por entrada.** Si una entrada habla de dos cosas, divídela.
2. **Solo hechos verificables.** Basa cada entrada en código, configuración o
   en lo que te dijo una persona. Si algo es una inferencia, dilo
   explícitamente ("Inferido de …; confirmar con el equipo").
3. **No dupliques.** Antes de crear, busca entradas existentes sobre el mismo
   tema. Si una entrada vigente es incorrecta u obsoleta, no la borres ni la
   reescribas: crea una nueva con `supersedes: [<id>]` y cambia la anterior a
   `status: superseded` (o usa `bita supersede <id> --by <id>`).
4. **Explica el porqué**, no solo el qué: el código ya dice el qué.
5. **Nada de secretos** (tokens, contraseñas, datos personales).
6. **No toques archivos fuera de `.bitacora/context/`** al llenar el contexto.
7. Si `bita new <sección>` está disponible, úsalo para crear la entrada con un
   ID válido; si no, escribe el archivo a mano siguiendo este formato.

## Arranque: documentar un proyecto con código existente

Si las secciones están vacías y el repositorio ya tiene código, haz un primer
levantamiento antes de cualquier otra tarea:

1. **Reconoce el proyecto.** Lee el README, los manifiestos (`go.mod`,
   `package.json`, `pyproject.toml`, `pom.xml`, `Cargo.toml`, …), la
   configuración de build/CI/despliegue y la estructura de carpetas de primer
   nivel. Revisa `git log` para entender la evolución reciente.
2. **`arquitectura`.** Una entrada general (componentes, cómo se comunican,
   puntos de entrada, almacenamiento) y una por componente o servicio
   importante.
3. **`decisiones-tecnicas`.** Lenguaje, frameworks, base de datos, librerías
   clave, estrategia de pruebas y despliegue. Una entrada por decisión, con la
   razón si se puede deducir (de commits, comentarios o documentación).
4. **`convenciones`.** Estructura de paquetes, nombrado, manejo de errores,
   logging, pruebas, formato de commits, idioma de código y comentarios.
   Extráelas de patrones repetidos en el código, no de un solo caso.
5. **`logica-negocio`.** Entidades del dominio, reglas, validaciones, estados y
   flujos que el código hace cumplir. Cita la función o archivo donde vive
   cada regla.
6. **Prioriza** lo que un agente nuevo necesitaría para no romper nada; es
   mejor 10–20 entradas precisas que 100 superficiales.
7. **Marca las dudas.** Si no puedes confirmar algo, escríbelo como inferencia
   y menciónalo en tu resumen final para que una persona lo valide.
8. Al terminar, resume qué entradas creaste por sección y qué quedó pendiente.
   Las entradas se revisan con `bita status` / `bita check` y se envían con
   `bita propose -m "<mensaje>"`.

## Mantenimiento continuo

Después del arranque, mientras trabajas en el proyecto:

- Al tomar una decisión técnica nueva, agrega una entrada en
  `decisiones-tecnicas` (o reemplaza la anterior si la contradice).
- Al descubrir una regla de negocio implícita en el código, regístrala.
- Si notas que el código ya no cumple una entrada vigente, no la cambies en
  silencio: avisa a la persona y propón la entrada que la reemplaza.
