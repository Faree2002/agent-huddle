## Qué cambia

<!-- Una o dos frases. Enlazá el issue si existe. -->

## Cómo se probó

- [ ] `gofmt -l .` sin resultados
- [ ] `go vet ./...` y `GOOS=windows go vet ./...`
- [ ] `go test -race ./...`
- [ ] Probado en Windows (si toca la app, la bandeja, el instalador o los hooks)

## Principios

- [ ] No agrega llamadas a modelos ni hooks `prompt`/`agent` (cero tokens adicionales).
- [ ] No guarda contenido de archivos ni salidas de herramientas.
- [ ] Los datos inferidos se marcan como tales.
- [ ] Docs y `CHANGELOG.md` actualizados si cambia algo visible.
