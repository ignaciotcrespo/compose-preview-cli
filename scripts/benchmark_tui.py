#!/usr/bin/env python3
"""Measure request/edit to published PNG in a real persistent TUI (Unix PTY)."""
import argparse
import fcntl
import hashlib
import json
import math
import os
from pathlib import Path
import pty
import select
import signal
import statistics
import struct
import tempfile
import termios
import time


def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--binary',type=Path,required=True)
    p.add_argument('--project',type=Path,required=True)
    p.add_argument('--source',type=Path,required=True)
    p.add_argument('--preview',required=True)
    p.add_argument('--samples',type=int,default=5)
    p.add_argument('--output',type=Path,required=True)
    p.add_argument('--extra-arg',action='append',default=[],help='argument forwarded to the TUI (repeatable)')
    args=p.parse_args()
    if args.samples<1: p.error("--samples must be positive")
    source=args.source.resolve()
    original=source.read_bytes()
    needle=b'label = "Password"'
    if needle not in original: p.error('expected preview label is absent')
    artifacts=Path(tempfile.mkdtemp(prefix='compose-preview-tui-benchmark-'))
    (artifacts/'source.original').write_bytes(original)
    env=os.environ.copy()
    env.update(TERM='xterm-256color',COMPOSE_PREVIEW_SHARED_DIR=str(artifacts/'viewer'))
    env.pop('COMPOSE_PREVIEW_ELECTRON',None)
    pid,fd=pty.fork()
    if pid==0:
        os.execve(str(args.binary.resolve()),[str(args.binary.resolve()),str(args.project.resolve()),'--target','@debug']+args.extra_arg,env)
    fcntl.ioctl(fd,termios.TIOCSWINSZ,struct.pack('HHHH',40,160,0,0))
    transcript=bytearray()
    expected=original
    results={'project':str(args.project.resolve()),'preview':args.preview,'binary':str(args.binary.resolve()),'extraArgs':args.extra_arg,
             'endpoint':'published current.png + hasScreenshot state (10ms observer); includes watch/debounce for edits',
             'artifacts':str(artifacts),'complete':False,'samples':[]}
    def state():
        try: return json.loads((artifacts/'viewer/state.json').read_text())
        except (OSError,ValueError): return {}
    def png_hash():
        try: return hashlib.sha256((artifacts/'viewer/current.png').read_bytes()).hexdigest()
        except OSError: return None
    def wait(predicate,timeout=120):
        deadline=time.monotonic()+timeout
        while time.monotonic()<deadline:
            ready,_,_=select.select([fd],[],[],0.01)
            if ready:
                try: transcript.extend(os.read(fd,65536))
                except OSError: break
            current=state()
            if current.get('error'): raise RuntimeError(current['error'])
            if predicate(current): return current
        raise RuntimeError('TUI timeout; see '+str(artifacts/'terminal.log'))
    def save():
        groups={}
        for row in results['samples']: groups.setdefault(row['scenario'],[]).append(row['elapsedMs'])
        results['summary']={name:{'samples':len(values),'medianMs':round(statistics.median(values),2),
                         'p95Ms':round(sorted(values)[math.ceil(len(values)*.95)-1],2)} for name,values in groups.items()}
        args.output.parent.mkdir(parents=True,exist_ok=True)
        args.output.write_text(json.dumps(results,indent=2)+'\n')
        (artifacts/'terminal.log').write_bytes(transcript)
    def interrupted(signum,frame): raise KeyboardInterrupt('benchmark interrupted')
    signal.signal(signal.SIGTERM,interrupted)
    try:
        wait(lambda s: b'host' in transcript)
        os.write(fd,b'/')
        time.sleep(.05)
        os.write(fd,args.preview.encode())
        time.sleep(.05)
        os.write(fd,b'\r')
        wait(lambda s: s.get('fqn','').endswith('.'+args.preview))
        os.write(fd,b'\r')
        wait(lambda s:s.get('hasScreenshot') is True)
        for scenario in ('warm','edit'):
            for i in range(args.samples):
                previous=state().get('timestamp')
                previous_hash=png_hash()
                start=time.perf_counter_ns()
                if scenario=='warm': os.write(fd,b'\r')
                else:
                    if source.read_bytes()!=expected: raise RuntimeError('concurrent source edit')
                    expected=original.replace(needle,('label = "TUI Bench %03d"'%(i+1)).encode(),1)
                    source.write_bytes(expected)
                wait(lambda s:s.get('hasScreenshot') is True and s.get('timestamp')!=previous and (scenario=='warm' or png_hash()!=previous_hash))
                row={'scenario':scenario,'sample':i+1,'elapsedMs':round((time.perf_counter_ns()-start)/1e6,3),
                     'pngSha256':png_hash()}
                results['samples'].append(row)
                save()
                print(json.dumps(row),flush=True)
        results['complete']=True
    except BaseException as exc:
        results['failure']={'type':type(exc).__name__,'message':str(exc)}
        raise
    finally:
        try:
            if source.read_bytes()==expected:
                if expected!=original: source.write_bytes(original)
                results['sourceRestored']=source.read_bytes()==original
            else: results['sourceRestored']=False
            os.write(fd,b'q')
            deadline=time.monotonic()+5
            while time.monotonic()<deadline:
                if os.waitpid(pid,os.WNOHANG)[0]: break
                ready,_,_=select.select([fd],[],[],.05)
                if ready:
                    try: transcript.extend(os.read(fd,65536))
                    except OSError: pass
            else:
                os.kill(pid,signal.SIGTERM)
                os.waitpid(pid,0)
        finally:
            os.close(fd)
            save()
    print(json.dumps(results['summary'],indent=2),flush=True)


if __name__=='__main__': main()
