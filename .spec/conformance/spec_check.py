"""Compile the published contract and its vectors without a checkout of the SUT."""
import ast, json, pathlib, re, subprocess
root=pathlib.Path(__file__).resolve().parents[1]
contract=json.loads((root/'contracts/api.json').read_text())
policy=json.loads((root/'policy.json').read_text())
def visit(s):
    if isinstance(s,list):
        for v in s:visit(v)
    elif isinstance(s,dict):
        if '$ref' in s: assert s['$ref'] in contract['definitions'],s
        if 'properties' in s and isinstance(s['properties'],dict) and isinstance(s.get('required'),list):
            assert set(s['required']) <= set(s['properties']),s
        for v in s.values(): visit(v)
visit(contract)
for key in ('id','path'):
    ids=[(e['method'] if key=='path' else '',e[key]) for e in contract['endpoints']]
    assert len(ids)==len(set(ids))
for e in contract['endpoints']:
    if e['id']=='oauth.consent':
        assert e['method']=='POST' and e['responses']['303']['headers']['Location']=={'type':'string'}
    else:assert any(k.startswith('2') for k in e['responses']),e
for f in policy['spec_refs']+policy['twins']: assert (root.parent/f).exists(),f
for f in root.rglob('*.py'):ast.parse(f.read_text(),filename=str(f))
for f in root.rglob('*.mjs'): subprocess.run(['node','--check',str(f)],check=True)
for f in root.rglob('*.json'):json.loads(f.read_text())
for name in contract['mcp'].get('contracts',{}):assert name in contract['mcp']['tools']
print(f"Compiled {len(contract['endpoints'])} routes, {len(contract['mcp']['tools'])} MCP tools, and spec vectors")
