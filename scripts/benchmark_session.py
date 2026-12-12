#!/usr/bin/env python3
"""Benchmark a persistent JSONL preview session and reject stale generations."""
import argparse
import hashlib
import json
import math
import os
from pathlib import Path
import select
import signal
import statistics
import subprocess
import tempfile
import time


def digest(data):
    return hashlib.sha256(data).hexdigest()


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary',type=Path,required=True)
    parser.add_argument('--project',type=Path,required=True)
    parser.add_argument('--source',type=Path,required=True)
    parser.add_argument('--fqn',required=True)
    parser.add_argument('--target',default='@debug')
    parser.add_argument('--samples',type=int,default=10)
    parser.add_argument('--output',type=Path,required=True)
    parser.add_argument('--check-resources',action='store_true')
    parser.add_argument('--namespace',help='Android R namespace (required with --check-resources)')
    args=parser.parse_args()
    if args.samples<1: parser.error('--samples must be positive')
    if args.check_resources and not args.namespace:
        parser.error('--check-resources requires --namespace for your project')
    root,source=args.project.resolve(),args.source.resolve()
    original=source.read_bytes()
    needle=b'label = "Password"'
    if needle not in original: parser.error('expected preview label is absent')
    work=Path(tempfile.mkdtemp(prefix='compose-preview-persistent-benchmark-'))
    (work/'source.original').write_bytes(original)
    result={'project':str(root),'target':args.target,'fqn':args.fqn,'binary':str(args.binary.resolve()),
            'startedAt':time.strftime('%Y-%m-%dT%H:%M:%S%z'),'originalSourceSha256':digest(original),
            'artifacts':str(work),'complete':False,'samples':[],'checks':[]}
    log=(work/'stderr.log').open('w')
    process=subprocess.Popen([str(args.binary.resolve()),str(root),'--target',args.target,'--session-stdio'],
                             stdin=subprocess.PIPE,stdout=subprocess.PIPE,stderr=log,text=True,bufsize=1)
    expected=original
    sequence=0
    owned_pids=set()
    resource=root/'src/androidMain/res/values/compose_preview_session_probe.xml'
    resource_created=False
    resource_expected=None
    def save():
        groups={}
        for row in result['samples']: groups.setdefault(row['scenario'],[]).append(row['wallMs'])
        result['summary']={name:{'samples':len(values),'medianMs':round(statistics.median(values),3),
                          'p95Ms':round(sorted(values)[math.ceil(.95*len(values))-1],3)} for name,values in groups.items()}
        args.output.parent.mkdir(parents=True,exist_ok=True)
        args.output.write_text(json.dumps(result,indent=2)+'\n')
    def write_source(data):
        nonlocal expected
        if source.read_bytes()!=expected: raise RuntimeError('concurrent source change; refusing to overwrite')
        source.write_bytes(data);expected=data
    def send(name):
        nonlocal sequence
        sequence+=1
        directory=work/(str(sequence)+'-'+name)
        request={'id':sequence,'fqns':[args.fqn],'output':str(directory)}
        process.stdin.write(json.dumps(request)+'\n');process.stdin.flush()
        return sequence
    def receive(request_id):
        if not select.select([process.stdout],[],[],180)[0]: raise RuntimeError('session response timeout')
        line=process.stdout.readline()
        if not line: raise RuntimeError('session exited; see '+str(work/'stderr.log'))
        response=json.loads(line)
        if response.get('id')!=request_id: raise RuntimeError('response generation mismatch')
        if response.get('rendererPid'): owned_pids.add(response['rendererPid'])
        (work/(str(request_id)+'-response.json')).write_text(json.dumps(response,indent=2)+'\n')
        return response
    def image_hash(response):
        if not response.get('success'): raise RuntimeError(response.get('error','render failed'))
        images=response.get('images',[])
        if not images: raise RuntimeError('success without images')
        data=Path(images[0]['imagePath']).read_bytes()
        if not data.startswith(b'\x89PNG\r\n\x1a\n') or digest(data)!=images[0]['sha256']:
            raise RuntimeError('invalid/mismatched image output')
        return digest(data)
    def sample(scenario,index,edit=None):
        start=time.perf_counter_ns()
        if edit is not None: write_source(edit)
        response=receive(send(scenario))
        current=image_hash(response)
        row={'scenario':scenario,'sample':index,'wallMs':round((time.perf_counter_ns()-start)/1e6,3),
             'backend':response.get('backend'),'timings':response['timings'],'pngSha256':current,'sourceSha256':digest(expected),
             'fingerprint':response.get('fingerprint'),'rendererPid':response.get('rendererPid')}
        result['samples'].append(row);save();print(json.dumps(row),flush=True)
        return current
    def check(name,condition):
        result['checks'].append({'name':name,'passed':bool(condition)});save()
        if not condition: raise RuntimeError('freshness check failed: '+name)
    def interrupted(signum,frame): raise KeyboardInterrupt('benchmark interrupted')
    signal.signal(signal.SIGTERM,interrupted)
    try:
        previous=sample('startup',0)
        for i in range(args.samples): previous=sample('warm',i+1)
        for i in range(args.samples):
            edit=original.replace(needle,('label = "Fast%04d"'%(i+1)).encode(),1)
            current=sample('edit',i+1,edit)
            check('edit %d changes pixels'%(i+1),current!=previous)
            previous=current
        stat=source.stat()
        edit=original.replace(needle,b'label = "Same0001"',1)
        check('preserved-metadata edit has equal size',len(edit)==len(expected))
        write_source(edit);os.utime(source,ns=(stat.st_atime_ns,stat.st_mtime_ns))
        response=receive(send('same-metadata'))
        current=image_hash(response)
        check('same-size same-mtime edit changes pixels',current!=previous)
        valid=expected;valid_hash=current
        write_source(original.replace(needle,b'label = __COMPOSE_SESSION_INVALID__',1))
        failed=receive(send('compile-error'))
        check('compile error returns no images',not failed.get('success') and not failed.get('images'))
        check('compile error includes diagnostics','COMPOSE_SESSION_INVALID' in failed.get('error',''))
        write_source(valid)
        fixed=receive(send('compile-recovery'))
        check('same session recovers after compile error',image_hash(fixed)==valid_hash)
        write_source(original.replace(needle,b'label = "Race0001"',1))
        request=send('racing-source')
        time.sleep(.05)
        write_source(original.replace(needle,b'label = "Race0002"',1))
        raced=receive(request)
        check('mid-render edit is rejected',not raced.get('success') and 'changed during rendering' in raced.get('error',''))
        latest=receive(send('racing-recovery'))
        check('latest generation renders after rapid edits',image_hash(latest)!=valid_hash)
        if args.check_resources:
            if resource.exists(): raise RuntimeError('probe resource already exists; refusing to replace it')
            resource.parent.mkdir(parents=True,exist_ok=True)
            def write_resource(label):
                nonlocal resource_expected,resource_created
                if resource_created and resource.read_bytes()!=resource_expected: raise RuntimeError('concurrent resource change')
                resource_expected=('<resources><string name="compose_preview_session_probe">'+label+'</string></resources>\n').encode()
                resource.write_bytes(resource_expected);resource_created=True
            write_resource('Resource one')
            replacement=('label = androidx.compose.ui.res.stringResource('+args.namespace+'.R.string.compose_preview_session_probe)').encode()
            write_source(original.replace(needle,replacement,1))
            first=image_hash(receive(send('resource-initial')))
            write_resource('Resource two')
            second=image_hash(receive(send('resource-edit')))
            check('Android resource edit changes pixels',first!=second)
        result['complete']=True
    except BaseException as exc:
        result['failure']={'type':type(exc).__name__,'message':str(exc)}
        raise
    finally:
        try:
            if source.read_bytes()==expected:
                if expected!=original: source.write_bytes(original)
                result['sourceRestored']=source.read_bytes()==original
            else: result['sourceRestored']=False
            if resource_created:
                if resource.read_bytes()==resource_expected: resource.unlink();result['resourceRestored']=True
                else: result['resourceRestored']=False
            if process.poll() is None:
                try: process.stdin.write('{"op":"close"}\n');process.stdin.flush()
                except BrokenPipeError: pass
                try: process.wait(timeout=15)
                except subprocess.TimeoutExpired: process.terminate();process.wait(timeout=10)
            leaked=[]
            for pid in owned_pids:
                try: os.kill(pid,0);leaked.append(pid)
                except ProcessLookupError: pass
            result['rendererProcessesStopped']=not leaked
            if leaked: result['rendererProcessesStillAlive']=leaked
        finally:
            log.close();save()
    print(json.dumps({'summary':result['summary'],'checks':result['checks'],'rendererProcessesStopped':result['rendererProcessesStopped']},indent=2),flush=True)


if __name__=='__main__': main()
