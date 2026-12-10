# Renumbers Delta's javamap tables from one Java version's ids to another's, by block name +
# properties and item name (Mojang reports), without touching any Bedrock -> Java decision.
import json, re, sys
old_dir, new_dir, pkg, old_ver, new_ver = sys.argv[1:6]

def states(d):
    b = json.load(open(d + '/blocks.json'))
    by_id, by_key, blocks = {}, {}, []
    for name, blk in b.items():
        ids = []
        for s in blk['states']:
            k = (name, tuple(sorted(s.get('properties', {}).items())))
            by_id[s['id']] = k; by_key[k] = s['id']; ids.append(s)
        blocks.append((name, blk.get('properties', {}), ids))
    return by_id, by_key, blocks

def items(d):
    e = json.load(open(d + '/registries.json'))['minecraft:item']['entries']
    return {v['protocol_id']: k for k, v in e.items()}, {k: v['protocol_id'] for k, v in e.items()}

o_id, _, o_blocks = states(old_dir)
_, n_key, n_blocks = states(new_dir)
n_states = {name: ss for name, _, ss in n_blocks}
oi_id, _ = items(old_dir)
_, ni_key = items(new_dir)
missing = []

def st(x):
    k = o_id[x]
    if k in n_key:
        return n_key[k]
    # A property added in the new version: the new state with every old property, the block's
    # default for the rest.
    old = dict(k[1])
    c = [s for s in n_states[k[0]] if all(s.get('properties', {}).get(a) == v for a, v in old.items())]
    if not c:
        missing.append(k); return x
    return next((s for s in c if s.get('default')), c[-1])['id']

def it(x):
    n = oi_id[x]
    if n not in ni_key:
        missing.append(n); return x
    return ni_key[n]

def waterlog(blocks):
    out = []
    for name, props, ss in blocks:
        if 'waterlogged' not in props:
            continue
        ids = [s['id'] for s in ss]
        t = next(s for s in ss if s['properties']['waterlogged'] == 'true')
        f = dict(t['properties']); f['waterlogged'] = 'false'
        fid = next(s['id'] for s in ss if s['properties'] == f)
        out.append((min(ids), max(ids) + 1, fid - t['id']))
    return sorted(out)

p = pkg + '/blocks_gen.go'
s = open(p, encoding='utf-8').read()
# check our waterlog layout reproduces the existing table first
cur = [tuple(map(int, m)) for m in re.findall(r'\{(-?\d+), (-?\d+), (-?\d+)\}', s.split('var waterlogRanges')[1].split('\n}')[0])]
assert cur == waterlog(o_blocks), 'waterlogRanges layout differs from the old report'
s = re.sub(r'(0x[0-9a-f]{8})([0-9a-f]{8})', lambda m: m.group(1) + '%08x' % st(int(m.group(2), 16)), s)
head, rest = s.split('var nameDefault', 1)
nd, rest2 = rest.split('\n}', 1)
nd = re.sub(r'(":\s+)(\d+),', lambda m: m.group(1) + str(st(int(m.group(2)))) + ',', nd)
s = head + 'var nameDefault' + nd + '\n}' + rest2
a, b = s.split('var waterlogRanges', 1)
_, after = b.split('\n}', 1)
s = a + 'var waterlogRanges = [...][3]int32{\n' + ''.join('\t{%d, %d, %d},\n' % w for w in waterlog(n_blocks)) + '}' + after
for c in ('JavaAir', 'JavaStone', 'JavaWater'):
    s = re.sub(r'(\t%s\s+int32 = )(\d+)' % c, lambda m: m.group(1) + str(st(int(m.group(2)))), s)
s = re.sub(r'const JavaStateCount = \d+', 'const JavaStateCount = %d' % len(n_key), s)
s = s.replace('Mojang %s reports' % old_ver, 'Mojang %s reports' % new_ver).replace('Java %s block' % old_ver, 'Java %s block' % new_ver)
open(p, 'w', encoding='utf-8', newline='\n').write(s)

p = pkg + '/items_gen.go'
s = open(p, encoding='utf-8').read()
head, body = s.split('var itemByName', 1)
body = re.sub(r'(\}?:\s+)(\d+),', lambda m: m.group(1) + str(it(int(m.group(2)))) + ',', body)
s = head + 'var itemByName' + body
for c in ('JavaItemAir', 'JavaItemBarrier'):
    s = re.sub(r'(\t%s\s+int32 = )(\d+)' % c, lambda m: m.group(1) + str(it(int(m.group(2)))), s)
s = re.sub(r'const JavaItemCount = \d+', 'const JavaItemCount = %d' % len(ni_key), s)
s = s.replace('Mojang %s reports' % old_ver, 'Mojang %s reports' % new_ver).replace('Java %s items' % old_ver, 'Java %s items' % new_ver)
open(p, 'w', encoding='utf-8', newline='\n').write(s)
p = pkg + '/biomes_gen.go'
s = open(p, encoding='utf-8').read().replace('Mojang %s reports' % old_ver, 'Mojang %s reports' % new_ver)
open(p, 'w', encoding='utf-8', newline='\n').write(s)
print('missing in', new_ver, ':', sorted(set(map(str, missing)))[:20], len(set(map(str, missing))))
