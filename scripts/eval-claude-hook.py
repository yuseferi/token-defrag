"""Compare native hooks and proxy using the installed Claude CLI and a loopback mock."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


class Provider(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        req = json.loads(self.rfile.read(int(self.headers['Content-Length'])))
        messages = req.get('messages', [])
        results = [b for m in messages for b in m['content']
                   if isinstance(b, dict) and b.get('type') == 'tool_result']
        if results:
            value = results[-1]['content']
            self.server.output = value if isinstance(value, str) else ''.join(b['text'] for b in value)
        run = not results and 'buildtest' in str(messages)
        block = {'type': 'text', 'text': 'Done'}
        if run:
            block = {'type': 'tool_use', 'id': 'toolu_01test', 'name': 'Bash',
                     'input': {'command': 'cat fixture.log'}}
        data = json.dumps(dict(id='msg_test', type='message', role='assistant',
                               model=req.get('model'), content=[block],
                               stop_reason='tool_use' if run else 'end_turn',
                               usage=dict(input_tokens=100, output_tokens=15))).encode()
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(data)))
        self.end_headers()
        self.wfile.write(data)


def compare(binary, server, mode):
    with tempfile.TemporaryDirectory() as td:
        root = Path(td)
        log = ('progress step abc 12345\n' * 420 +
               'settings.env:2 ROUTE_BACKUP expected quartz (reference TD-4821)\n' +
               'progress step def 67890\n' * 420)
        (root / 'fixture.log').write_text(log)
        env = dict(PATH=os.environ['PATH'], HOME=td, CLAUDE_CONFIG_DIR=td+'/config',
                   TOKENDEFRAG_HOME=td+'/data', ANTHROPIC_API_KEY='mock',
                   ANTHROPIC_BASE_URL=f'http://127.0.0.1:{server.server_port}',
                   CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC='1', DISABLE_AUTOUPDATER='1')

        def execute(args):
            subprocess.run(args, cwd=td, env=env, stdout=subprocess.DEVNULL,
                           check=True, timeout=45)

        if mode != 'baseline':
            flags = [] if mode == 'shadow' else ['--live']
            execute([binary, 'claude', 'install-hooks', *flags])
        launcher = ['claude']
        if mode in ('proxy', 'proxy-shadow'):
            launcher = [binary, 'claude', '--live' if mode == 'proxy' else '--shadow']
        server.output = ''
        execute(launcher + ['-p', 'buildtest', '--model', 'claude-sonnet-4-6',
                            '--no-session-persistence', '--strict-mcp-config',
                            '--disable-slash-commands', '--tools', 'Bash',
                            '--allowedTools', 'Bash(cat fixture.log)', '--max-turns', '2'])
        output = server.output
        if 'ROUTE_BACKUP expected quartz (reference TD-4821)' not in output:
            raise RuntimeError(f'{mode}: missing diagnostic or tool result')
        print(f'{mode}: {len(output)} tool-result characters, diagnostic retained', flush=True)
        if mode == 'live':
            files = list((root / 'data' / 'condensed').glob('*.txt'))
            if len(files) != 1 or files[0].read_text().strip() != log.strip():
                raise RuntimeError('hook recovery failed')
        return output


if __name__ == '__main__':
    with ThreadingHTTPServer(('127.0.0.1', 0), Provider) as mock:
        threading.Thread(target=mock.serve_forever, daemon=True).start()
        results = {mode: compare(str(Path(sys.argv[1]).resolve()), mock, mode)
                   for mode in ('baseline', 'shadow', 'live', 'proxy-shadow', 'proxy')}
        mock.shutdown()
    if not results['baseline'] == results['shadow'] == results['proxy-shadow']:
        raise RuntimeError('shadow changed the result or the hook ran alongside the proxy')
    if len(results['live']) >= len(results['baseline']):
        raise RuntimeError('unexpected shadow or live result')
