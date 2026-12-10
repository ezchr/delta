import json, sys
rep, ver, out = sys.argv[1:4]
b = json.load(open(rep + '/blocks.json'))
lines = []
for name, blk in sorted(b.items(), key=lambda kv: min(s['id'] for s in kv[1]['states'])):
    ss = blk['states']
    first = min(s['id'] for s in ss)
    default = next(s['id'] for s in ss if s.get('default'))
    props = ';'.join('%s=%s' % (k, ','.join(v)) for k, v in sorted(blk.get('properties', {}).items()))
    lines.append('\t{"%s", %d, %d, "%s"},\n' % (name, first, default, props))
src = open(out, encoding='utf-8').read()
head = src.split('var javaBlockDefs = [...]javaBlockDef{\n')[0]
tail = src.split('var javaBlockDefs = [...]javaBlockDef{\n')[1].split('\n}\n', 1)[1]
new = head.replace("Mojang's 26.3", "Mojang's %s" % ver).replace('Java 26.3', 'Java %s' % ver) + 'var javaBlockDefs = [...]javaBlockDef{\n' + ''.join(lines) + '}\n' + tail
if len(sys.argv) > 4:
    print('identical' if new.replace('\r', '') == src.replace('\r', '') else 'DIFFERENT')
else:
    open(out, 'w', encoding='utf-8', newline='\n').write(new)
