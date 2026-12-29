"""Bounded local measurements. Run from the repository root after building."""
from collections import Counter, defaultdict
from pathlib import Path
from tempfile import TemporaryDirectory
from urllib.request import Request, build_opener, ProxyHandler
import json
import sqlite3
import subprocess
import time

http = build_opener(ProxyHandler({}))


def api(endpoint, body=None):
    request = Request(url + '/api/' + endpoint,
                      data=json.dumps(body).encode() if body is not None else None,
                      headers={'Content-Type': 'application/json'})
    with http.open(request, timeout=5) as r:
        return json.load(r)


def memory():
    """Sum resident pages across the supervisor and its live children."""
    root = Path('/proc') / str(proc.pid)
    children = set()
    for task in (root / 'task').iterdir():
        try:
            children.update((task / 'children').read_text().split())
        except FileNotFoundError:
            pass
    kib = 0
    for pid in children | {str(proc.pid)}:
        try:
            for line in (Path('/proc') / pid / 'status').read_text().splitlines():
                if line.startswith('VmRSS:'):
                    kib += int(line.split()[1])
        except FileNotFoundError:
            pass
    return kib / 1024


def wait_until(condition):
    deadline = time.monotonic() + 40
    while time.monotonic() < deadline:
        time.sleep(.15)
        samples.append(memory())
        status = api('status')
        if condition(status):
            return status
    raise TimeoutError('workload or detection deadline')


def audit(run):
    # Cross-check raw telemetry independently of the application's link function.
    traces = defaultdict(list)
    for payload, log in db.execute('SELECT payload,log FROM spans WHERE started BETWEEN ? AND ?',
                                   (run['Start'], run['End'])):
        s, entry = json.loads(payload), json.loads(log)
        assert s['Trace'] == entry['Trace'] and s['ID'] == entry['Span']
        traces[s['Trace']].append(s)
    connected = 0
    for spans in traces.values():
        by_id = {s['ID']: s for s in spans}
        roots = [s for s in spans if not s['Parent']]
        if len(roots) != 1 or roots[0]['Service'] != 'gateway':
            continue
        valid = True
        for s in spans:
            p = by_id.get(s['Parent'])
            if s['Parent']:
                valid &= bool(p and p['Kind'] != s['Kind'] and
                              (p['Peer'] if s['Kind'] == 'server' else p['Service']) == s['Service'])
            if s['Kind'] == 'client':
                valid &= sum(child['Parent'] == s['ID'] for child in spans) == 1
            valid &= s['End'] >= s['Start']
        connected += valid
    return dict(traces=len(traces), linked=connected, spans=sum(map(len, traces.values())))


def benchmark():
    cases = [('baseline', '', 0), ('latency', 'inventory', 210),
             ('failure', 'payment', 100), ('offline', 'payment', 0),
             ('timeout', 'inventory', 680), ('compound', 'inventory', 210)]
    rows, outcomes = [], Counter(correct=0, incorrect=0, ambiguous=0, insufficient=0)
    for name, target, intensity in cases:
        normal = name == 'baseline'
        api('fault', dict(Scenario=name, Target=target, Intensity=intensity, Seconds=40))
        api('traffic', dict(Total=500 if normal else 30, Clients=20 if normal else 8,
                            Rate=80 if normal else 18, Timeout=1600, Seed=41))
        state = wait_until(lambda s: s['Run']['End'])
        run = state['Run']
        row = dict(scenario=name, intensity=intensity, workload=run, audit=audit(run))
        rows.append(row)
        print(name, run['Success'], run['Failed'], row['audit'], flush=True)
        if normal:
            assert state['Incident'] is None and state['Reference']
            continue
        wait_until(lambda s: s['Incident'] and
                   max(s['Incident']['Finding']['Slow'], s['Incident']['Finding']['Failed']) >= run['Total'])
        api('verify', {})
        wait_until(lambda s: not s['Incident'])
        incident = api('incidents')[0]
        finding = incident['Finding']
        actual = [c['Service'] for c in finding['Candidates'] or []]
        # Only compare the finalized finding with the experimental target here.
        expected = [target, 'payment'] if name == 'compound' else [target]
        result = ('insufficient' if not actual else 'ambiguous' if len(actual) > 1 else
                  'correct' if actual == expected else 'incorrect')
        outcomes[result] += 1
        row.update(detection_ms=(incident['ID']-run['Start']) / 1000,
                   candidates=actual, expected=expected, outcome=result,
                   verification_ms=incident['VerificationMS'], verified=incident['Verified'],
                   recovery=incident['Recovery'], recovery_audit=audit(incident['Recovery']))
    return dict(product='FaultAtlas 1.0.0', peak_sampled_rss_mib=max(samples),
                rss_samples=len(samples), evaluation=outcomes, cases=rows)


with TemporaryDirectory(prefix='faultatlas-bench-') as tmp:
    file = str(Path(tmp) / 'trial.db')
    flags = ['-'+role+'-port=0' for role in ('control', 'gateway', 'order', 'inventory', 'payment')]
    proc = subprocess.Popen(['./faultatlas', '-db', file, *flags], stderr=subprocess.PIPE, text=True)
    try:
        url = proc.stderr.readline().strip().split()[-1]
        assert url.startswith('http://127.0.0.1:')
        samples = []
        db = sqlite3.connect('file:'+file+'?mode=ro', uri=True)
        results = benchmark()
        db.close()
        Path('benchmarks/results.json').write_text(json.dumps(results, indent=2)+'\n')
        print(results['evaluation'], results['peak_sampled_rss_mib'])
    finally:
        proc.terminate()
        proc.wait(timeout=10)
