# bedrockpack

Turns Bedrock Edition resource packs into a Java Edition resource pack, and plays the packs' entity
animations. Delta uses it; any Go server can:

    go get github.com/ezchr/delta/bedrockpack

- `javapack`: `Convert` makes the Java pack (zip and SHA-1) from pack folders (`ReadDir`) or zips
  (`ReadSource`): custom entities, items, armour, blocks, glyphs and texts.
- `anim`: an animated entity is drawn as a few item displays. `NewModel(...).Rig().NewState` runs its
  animations, and `Ahead` works out the fewest poses to send so that the client's own interpolation
  shows them.
- `particles`: which Java particle shows a Bedrock particle effect. Vanilla effects come from a table made
  from [Geyser](https://github.com/GeyserMC/Geyser)'s mappings (MIT, `particles/LICENSE-Geyser`), a pack's
  own are matched by their colour, size, amount, motion and texture (`Result.Particles`). `Emitters` plays
  them within a limit per effect; `State.Emit` connects the ones animations start.
- `molang`: the expressions the animations use.

Java pack files in `Input.Files` win over converted ones. Packs are for Java 26.2 to 26.4, or for
1.21.4 and later with `Input.OldClients`.
