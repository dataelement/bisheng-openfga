"""Fail closed unless every mandatory suite ran real passing subtests."""
import json
import sys

root = 'TestXuguIntegration'
suites = {root + '/' + name for name in ('Storage', 'Check', 'ListObjects', 'ListUsers')}
passed = set()
for line in sys.stdin:
    event = json.loads(line)
    name = event.get('Test', '')
    if event['Action'] == 'output':
        sys.stderr.write(event.get('Output', ''))
    if event['Action'] == 'fail' or (event['Action'] == 'skip' and name in suites | {root}):
        sys.exit('Xugu integration failure or missing suite: ' + name)
    if event['Action'] == 'pass':
        passed.add(name)
for name in sorted(suites):
    if name not in passed or not any(p.startswith(name + '/') for p in passed):
        sys.exit('No passing integration cases for ' + name)
if root not in passed:
    sys.exit('Xugu integration run incomplete')
