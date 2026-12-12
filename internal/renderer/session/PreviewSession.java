// Experimental, version-specific bridge to the installed Android CLI 1.1.16717390.
// Gradle Tooling API is supported; PreviewManager is NOT a stable public API.
import com.android.cli.ansi.Terminal;
import com.android.cli.buildgen.AndroidRunfiles;
import com.android.cli.preview.OutputFormat;
import com.android.cli.preview.PreviewManager;
import com.android.cli.preview.DaemonInfoKt;
import java.util.concurrent.TimeUnit;
import com.android.cli.services.*;
import com.google.gson.*;
import org.gradle.tooling.*;
import java.io.*;
import java.nio.charset.StandardCharsets;
import java.nio.file.*;
import java.util.*;

public final class PreviewSession {
    static final Gson JSON = new Gson();
    static List<Path> paths(JsonArray values) {
        var paths = new ArrayList<Path>();
        for (var value : values) paths.add(Path.of(value.getAsString()));
        return paths;
    }
    // The info file lives in this helper's private directory. Parent identity
    // additionally prevents cleanup from touching another frontend's renderer.
    static void stopOwnedRenderer(Path infoFile) {
        try {
            var info=DaemonInfoKt.readDaemonInfo(infoFile);
            if(info==null) return;
            var process=ProcessHandle.of(info.getPid()).orElse(null);
            if(process==null || process.parent().map(parent -> parent.pid()!=ProcessHandle.current().pid()).orElse(true)) return;
            process.destroy();
            try {process.onExit().get(2,TimeUnit.SECONDS);}
            catch(Exception timeout) {if(process.isAlive()) process.destroyForcibly();}
        } catch(Exception ignored) {}
    }
    public static void main(String[] args) throws Exception {
        Path root=Path.of(args[0]), packs=Path.of(args[1]), gradleHome=Path.of(args[2]), work=Path.of(args[3]);
        Files.createDirectories(work);
        Path manifest=work.resolve("runfiles.json");
        String task=args.length>4?args[4]:":generateDebugComposePreviewRunfiles";
        var sys=new SysInfoService() {
            public Platform getPlatform(){return Platform.MAC;}
            public CpuArch getCpuArch(){return CpuArch.AARCH64;}
            public Path getUserHome(){return Path.of(System.getProperty("user.home"));}
            public Path getAndroidUserHome(){
                String override=System.getenv("ANDROID_USER_HOME");
                return override==null || override.isEmpty()?getUserHome().resolve(".android"):Path.of(override);
            }
        };
        Path rendererInfo=work.resolve("renderer");
        var manager=new PreviewManager(name -> packs.resolve(name),new Terminal(sys),rendererInfo,null);
        var cancellation=GradleConnector.newCancellationTokenSource();
        Runtime.getRuntime().addShutdownHook(new Thread(() -> {stopOwnedRenderer(rendererInfo);cancellation.cancel();}));
        var connector=GradleConnector.newConnector().forProjectDirectory(root.toFile()).useInstallation(gradleHome.toFile());
        PrintStream protocol=System.out;
        try (ProjectConnection connection=connector.connect(); var input=new BufferedReader(new InputStreamReader(System.in,StandardCharsets.UTF_8))) {
            protocol.println("{\"ready\":true}");
            for(String line;(line=input.readLine())!=null;) {
                var request=JsonParser.parseString(line).getAsJsonObject();
                if(request.has("op") && request.get("op").getAsString().equals("close")) break;
                if(!request.has("requestId")) throw new IllegalArgumentException("requestId is required");
                long start=System.nanoTime(),built=0,rendered=0;
                var response=new JsonObject();
                var buildLog=new ByteArrayOutputStream();
                try {
                    // Explicit VFS invalidation closes the race between a file
                    // save and Gradle's asynchronous OS watcher notification.
                    var changed=new ArrayList<Path>();
                    if(request.has("changedPaths") && !request.get("changedPaths").isJsonNull()) {
                        for(var path:request.getAsJsonArray("changedPaths")) changed.add(Path.of(path.getAsString()));
                    }
                    if(!changed.isEmpty()) connection.notifyDaemonsAboutChangedPaths(changed);
                    var arguments=new ArrayList<String>(List.of("-I",packs.resolve("gradle/plugin/compose-preview-init.gradle").toString(),
                        "-Pcom.android.cli.gradle.plugin.dir="+packs.resolve("gradle/plugin"),"--console=plain"));
                    if(request.get("forceRebuild").getAsBoolean()) arguments.add("--rerun-tasks");
                    if(request.has("screenScript")) {
                        arguments.add("-I"); arguments.add(request.get("screenScript").getAsString());
                        arguments.add("-Pcompose.preview.screens="+request.get("screenConfig").getAsString());
                        arguments.add("--no-configuration-cache");
                    }
                    connection.newBuild().forTasks(task,"--compose-preview-manifest-file="+manifest)
                        .withArguments(arguments.toArray(String[]::new))
                        .withCancellationToken(cancellation.token()).setStandardOutput(buildLog).setStandardError(buildLog).run();
                    built=System.nanoTime();
                    var model=JsonParser.parseString(Files.readString(manifest)).getAsJsonObject();
                    var runfiles=new AndroidRunfiles(model.get("packageName").getAsString(),paths(model.getAsJsonArray("classpath")),
                        paths(model.getAsJsonArray("projectClasspath")),Path.of(model.get("resourceApk").getAsString()));
                    var fqns=new ArrayList<String>();
                    for(var fqn:request.getAsJsonArray("fqns")) fqns.add(fqn.getAsString());
                    Path output=Path.of(request.get("output").getAsString());
                    Files.createDirectories(output);
                    var renderJson=new ByteArrayOutputStream();
                    int exit;
                    System.setOut(new PrintStream(renderJson,true,StandardCharsets.UTF_8));
                    try {exit=manager.execute(runfiles,root,fqns,false,true,false,false,OutputFormat.JSON,output);}
                    finally {System.setOut(protocol);}
                    rendered=System.nanoTime();
                    response=JsonParser.parseString(renderJson.toString(StandardCharsets.UTF_8)).getAsJsonObject();
                    if(exit!=0) response.addProperty("success",false);
                } catch(Throwable error) {
                    response.addProperty("success",false);
                    response.addProperty("globalError",error.toString());
                    String log=buildLog.toString(StandardCharsets.UTF_8);
                    response.addProperty("buildLog",log.substring(Math.max(0,log.length()-65536)));
                }
                var timing=new JsonObject();
                timing.addProperty("totalMs",(System.nanoTime()-start)/1e6);
                if(built>0) timing.addProperty("buildMs",(built-start)/1e6);
                if(rendered>0) timing.addProperty("renderMs",(rendered-built)/1e6);
                response.add("timings",timing);
                response.add("requestId",request.get("requestId"));
                try {
                    var owned=DaemonInfoKt.readDaemonInfo(rendererInfo);
                    if(owned!=null) response.addProperty("rendererPid",owned.getPid());
                } catch(Exception ignored) {}
                protocol.println(JSON.toJson(response));
                protocol.flush();
            }
        } finally {stopOwnedRenderer(rendererInfo);connector.disconnect();}
    }
}
