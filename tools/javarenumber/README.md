# Moving Delta to a newer Java version

go-mcjava reads every id the bridge writes as its newest version's (package `latest`), so when a
go-mcjava update adds a newer Java version, Delta's numbered Java tables move to it in the same
change. `internal/javamap`'s `TestTablesMatchGoMcjava` fails until they do.

Packets and registry names need nothing: the bridge uses `github.com/ezchr/go-mcjava/latest`. Only
the tables that hold Java ids are renumbered, by block name + properties and item name, from
Mojang's reports of both versions (`java -DbundlerMainClass=net.minecraft.data.Main -jar server.jar --reports`):

    python tools/javarenumber/renumber_javamap.py <old reports> <new reports> core/internal/javamap 26.3 26.4
    python tools/javarenumber/javastates.py <new reports> 26.4 core/internal/blocks/javastates_gen.go

Pass `check` as a fourth argument to `javastates.py` to compare instead of writing (it must
reproduce the current file from the current version's reports). No Bedrock -> Java decision
changes; a property the new version adds takes the block's default. Then `go test ./...` in `core/`.
