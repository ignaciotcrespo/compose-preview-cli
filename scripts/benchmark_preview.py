#!/usr/bin/env python3
"""Measure fresh host renders; optionally make and restore a real Kotlin edit.

No build caches are deleted and no shared Gradle/preview daemons are stopped.
Cold samples use a one-shot renderer and a fresh single-use Gradle daemon.
"""
import argparse
import hashlib
import json
import math
import os
from pathlib import Path
import platform
import re
import signal
import statistics
import subprocess
import tempfile
import time


def sha(data):
    return hashlib.sha256(data).hexdigest()


def envelope(text):
    decoder = json.JSONDecoder()
    for match in re.finditer(r"(?:^|[\n\r])\s*(?=\{)", text):
        try:
            value, _ = decoder.raw_decode(text[match.end():])
            if isinstance(value, dict) and "success" in value:
                return value
        except ValueError:
            pass
    raise ValueError("No Android CLI JSON response")


def summary(rows):
    values = sorted(row["elapsedMs"] for row in rows)
    return {"samples": len(values), "medianMs": round(statistics.median(values), 2),
            "p95Ms": round(values[max(0, math.ceil(len(values)*0.95)-1)], 2),
            "minMs": round(min(values), 2), "maxMs": round(max(values), 2)}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--project", type=Path, required=True)
    parser.add_argument("--target", default="@debug")
    parser.add_argument("--fqn", required=True)
    parser.add_argument("--binary", type=Path, help="Measure compose-preview instead of native android preview")
    parser.add_argument("--studio", action="store_true", help="Measure the running Studio preview API instead")
    parser.add_argument("--studio-build-task", help="Gradle compilation task before edited Studio samples")
    parser.add_argument("--source", type=Path)
    parser.add_argument("--edit-from", default='label = "Password"')
    parser.add_argument("--cold-samples", type=int, default=0)
    parser.add_argument("--warm-samples", type=int, default=5)
    parser.add_argument("--edit-samples", type=int, default=0)
    parser.add_argument("--build-arg", action="append", default=[])
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    if min(args.cold_samples,args.warm_samples,args.edit_samples)<0:
        parser.error("sample counts cannot be negative")
    if not (args.cold_samples+args.warm_samples+args.edit_samples):
        parser.error("at least one sample is required")
    if args.studio and (args.binary or not args.source):
        parser.error("--studio requires --source and cannot be combined with --binary")
    if (args.binary or args.studio) and (args.cold_samples or args.build_arg):
        parser.error("cold/build-arg experiments require the native CLI")
    if args.edit_samples and not args.source:
        parser.error("--edit-samples requires --source")
    root = args.project.resolve()
    source = args.source.resolve() if args.source else None
    original = source.read_bytes() if source else None
    if source and args.edit_from.encode() not in original:
        parser.error("--edit-from is absent from source; refusing to change it")
    artifacts = Path(tempfile.mkdtemp(prefix="compose-preview-benchmark-"))
    if source:
        (artifacts/"source.original").write_bytes(original)
    results = {"project":str(root),"target":args.target,"fqn":args.fqn,
               "binary":str(args.binary.resolve()) if args.binary else ("Android Studio preview API" if args.studio else "android"),
               "platform":platform.platform(),"machine":platform.machine(),
               "complete":False,"startedAt":time.strftime("%Y-%m-%dT%H:%M:%S%z"),
               "source":str(source) if source else None,"studioBuildTask":args.studio_build_task,
               "originalSourceSha256":sha(original) if source else None,
               "artifacts":str(artifacts),"buildArgs":args.build_arg,"samples":[],
               "coldDefinition":"one-shot renderer + --no-daemon single-use Gradle; existing disk/build/compiler caches retained",
               "endpoint":"completed subprocess and readable, validated PNG; excludes terminal painting/browser polling"}
    expected = original
    previous_hash = None
    def save():
        groups = {}
        for row in results["samples"]:
            groups.setdefault(row["scenario"],[]).append(row)
        results["summary"]={name:summary(rows) for name,rows in groups.items()}
        args.output.parent.mkdir(parents=True,exist_ok=True)
        args.output.write_text(json.dumps(results,indent=2)+"\n")
    def sample(scenario,index,edit=None):
        nonlocal expected, previous_hash
        out = artifacts/(scenario+"-"+str(index))
        out.mkdir()
        if args.studio:
            command=["android","studio","render-compose-preview","--project="+str(root),
                     "--output-image-file="+str(out/"preview.png"),str(source),args.fqn.rsplit(".",1)[-1]]
        elif args.binary:
            command = [str(args.binary.resolve()),str(root),"--target",args.target,
                       "--screenshot",args.fqn,"--output",str(out/"preview.png")]
        else:
            command = ["android","preview","render",args.target,"--format=json",
                       "--fqn="+args.fqn,"--output="+str(out)]
            if scenario != "cold": command.append("--daemon")
            build_args = args.build_arg + (["--no-daemon"] if scenario=="cold" else [])
            if build_args: command.extend(["--"]+build_args)
        start = time.perf_counter_ns()
        if edit is not None:
            if source.read_bytes()!=expected:
                raise RuntimeError("Source changed concurrently; refusing to overwrite it")
            source.write_bytes(edit)
            expected = edit
        if args.studio and args.studio_build_task and scenario=="edit":
            build_command=[str(root/"gradlew"),args.studio_build_task]
            build=subprocess.run(build_command,cwd=root,stdout=subprocess.PIPE,stderr=subprocess.STDOUT,timeout=300)
            (out/"studio-build.log").write_bytes(build.stdout)
            if build.returncode: raise RuntimeError("Studio preparation build failed: "+str(out/"studio-build.log"))
        proc = subprocess.run(command,cwd=root,stdout=subprocess.PIPE,stderr=subprocess.PIPE,timeout=300)
        (out/"stdout.txt").write_bytes(proc.stdout)
        (out/"stderr.txt").write_bytes(proc.stderr)
        if proc.returncode:
            raise RuntimeError("Command failed; diagnostics in "+str(out))
        if args.binary or args.studio:
            images = sorted(out.rglob("*.png"))
        else:
            response=envelope(proc.stdout.decode(errors="replace"))
            if not response.get("success"):
                raise RuntimeError("Render failed: "+json.dumps(response))
            for result in response.get("results",[]):
                if result.get("error") or any(issue.get("severity")=="ERROR" for issue in result.get("issues",[])):
                    raise RuntimeError("Render issues: "+json.dumps(result))
            images=[Path(result["imagePath"]) for result in response.get("results",[]) if result.get("imagePath")]
        if not images: raise RuntimeError("No image generated")
        data = images[0].read_bytes()
        if not data.startswith(b"\x89PNG\r\n\x1a\n"):
            raise RuntimeError("Output is not PNG")
        elapsed=(time.perf_counter_ns()-start)/1e6
        current_hash=sha(data)
        if scenario=="edit" and current_hash==previous_hash:
            results.setdefault("rejected",[]).append({"scenario":scenario,"sample":index,"reason":"edited source returned the previous PNG","pngSha256":current_hash,"image":str(images[0])})
            raise RuntimeError("Edited source produced identical PNG; refusing to time stale pixels")
        previous_hash=current_hash
        stderr=proc.stderr.decode(errors="replace")
        build_logs=re.findall(r"Build log: ([^\r\n]+)",stderr)
        phases=[]
        for path in build_logs:
            log=Path(path).read_text(errors="replace")
            phases.extend(re.findall(r"[^\n]*(?:completed in|BUILD SUCCESSFUL)[^\n]*",log))
        row={"scenario":scenario,"sample":index,"elapsedMs":round(elapsed,3),
             "pngSha256":current_hash,"sourceSha256":sha(expected) if expected else None,
             "image":str(images[0]),"command":command,"buildLogs":build_logs,"buildPhases":phases,
             "studioPreparationBuild":args.studio_build_task if args.studio and scenario=="edit" else None}
        results["samples"].append(row)
        save()
        print(json.dumps({"scenario":scenario,"sample":index,"elapsedMs":row["elapsedMs"],"png":current_hash[:12]}),flush=True)
    def interrupted(signum,frame):
        raise KeyboardInterrupt("benchmark interrupted")
    signal.signal(signal.SIGTERM,interrupted)
    try:
        for i in range(args.cold_samples): sample("cold",i+1)
        # Initialize both shared daemons before timed warm/edit samples.
        if args.warm_samples or args.edit_samples:
            sample("warmup",0)
        for i in range(args.warm_samples): sample("warm",i+1)
        for i in range(args.edit_samples):
            replacement='label = "Benchmark %03d"' % (i+1)
            edit=original.replace(args.edit_from.encode(),replacement.encode(),1)
            sample("edit",i+1,edit)
        results["complete"]=True
    except BaseException as exc:
        results["failure"]={"type":type(exc).__name__,"message":str(exc)}
        raise
    finally:
        if source:
            if source.read_bytes()==expected:
                if expected!=original: source.write_bytes(original)
                results["sourceRestored"]=source.read_bytes()==original
            else:
                results["sourceRestored"]=False
                results["restoreConflict"]="Source edited concurrently; original backup: "+str(artifacts/"source.original")
        save()
    print(json.dumps(results["summary"],indent=2),flush=True)
    print("Results:",args.output,flush=True)


if __name__=="__main__":
    main()
