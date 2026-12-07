[CmdletBinding()]
param([ValidateSet('v5.20.0')][string]$Release,[string]$Repository,[string]$Output,[string]$ModelDirectory,[string]$TrustedPublicKey,[string]$FixtureDirectory)
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
$commits=@{'v5.20.0'='d23c996179a7003effc3ab23951d8b7c55b12fff'}
$epochs=@{'v5.20.0'='1796655473'}
$branches=@{'v5.20.0'='agentsql-v5110'}
$commit=$commits[$Release]
if((& git -C $Repository rev-parse HEAD).Trim() -cne $commit -or @(& git -C $Repository status --porcelain --untracked-files=all).Count){throw 'Exact source checkout is dirty or differs'}
$dockerExe='/usr/bin/docker'
if((& $dockerExe info --format '{{.DockerRootDir}}').Trim() -cne '/var/lib/docker'){throw 'Unexpected Linux release lab Docker root'}
$inputRoot=$FixtureDirectory
$context=Join-Path ([IO.Path]::GetDirectoryName($Output)) 'verified-native-image-context'
$rocky='rockylinux:8@sha256:9794037624aaa6212aeada1d28861ef5e0a935adaf93e4ef79837119f2a2d04c'
$syft='anchore/syft@sha256:f94e5d9fce1f2278491a8e3a63bd5f6ddb81fdfdbb8bf7a1637565c1d5344357'
if(-not $env:AGENTSQL_RELEASELAB_HOSTED_NATIVE){throw 'Exact native build receipts are required'}
$agentsqlNativeAssemblyOutput=$Output
$agentsqlNativeAssemblyRepo=$Repository
$agentsqlNativeAssemblyContext=$context
function Bind-NativeImageContext {
    if(Test-Path -LiteralPath (Join-Path $agentsqlNativeAssemblyContext 'VERIFIED-INPUTS.json')){return}
    $template=Join-Path $inputRoot 'Dockerfile'
    if((Get-FileHash -LiteralPath $template).Hash -cne 'D86C0D515CE771F18DAA8665B8458BF188F7611E8029FB84D5E9031AE9C4A372'){throw 'Reviewed native artifact-image template changed'}
    & /usr/bin/python3 (Join-Path $inputRoot 'prepare-artifact-image-inputs.py') --assets (Join-Path $agentsqlNativeAssemblyOutput 'assets') --context $agentsqlNativeAssemblyContext --version $Release --unsigned-local-source $commit | Out-Host
    if($LASTEXITCODE -ne 0){throw 'Exact native inputs failed inner and outer hash verification'}
    Copy-Item -LiteralPath $template -Destination (Join-Path $agentsqlNativeAssemblyContext 'Dockerfile')
    Copy-Item -LiteralPath (Join-Path $agentsqlNativeAssemblyRepo 'examples/docker/config.yaml') -Destination (Join-Path $agentsqlNativeAssemblyContext 'config.yaml')
    Copy-Item -LiteralPath (Join-Path $agentsqlNativeAssemblyRepo 'LICENSE') -Destination (Join-Path $agentsqlNativeAssemblyContext 'LICENSE')
}
$hostedEvidence=[Collections.Generic.List[object]]::new()
function Import-VerifiedHostedNativeRelease([string]$Arch) {
    $folder=Join-Path $env:AGENTSQL_RELEASELAB_HOSTED_NATIVE "native-$Release-$Arch"
    $receipt=Get-Content -LiteralPath (Join-Path $folder 'build-receipt.json') -Raw|ConvertFrom-Json
    $version=$Release
    if($receipt.source -cne $commit -or $receipt.version -cne $version -or $receipt.architecture -cne $Arch -or
       $receipt.runId -ne 47848262178 -or [string]$receipt.sourceDateEpoch -cne $epochs[$version]){throw 'Hosted native result differs from the production source and epoch'}
    $checks=@(Get-Content -LiteralPath (Join-Path $folder 'SHA256SUMS.hosted'))
    if($checks.Count -ne 6){throw 'Unexpected hosted file set'}
    foreach($check in $checks){
        if($check -cnotmatch '^([a-f0-9]{64})  ([A-Za-z0-9._-]+)$'){throw 'Invalid hosted file checksum'}
        $expected=$Matches[1]
        $name=$Matches[2]
        if((Get-FileHash -LiteralPath (Join-Path $folder $name)).Hash.ToLowerInvariant() -cne $expected){throw 'Hosted file changed during import'}
    }
    $archive="agentsql-$version-linux-$Arch.tar.gz"
    $dist=Join-Path $agentsqlNativeAssemblyRepo 'dist'
    $bin=Join-Path $agentsqlNativeAssemblyRepo 'bin'
    New-Item -ItemType Directory -Force -Path $dist,$bin | Out-Null
    foreach($name in @($archive,"$archive.sha256","go-version-metadata-$Arch.txt")){
       Copy-Item -LiteralPath (Join-Path $folder $name) -Destination (Join-Path $dist $name)
    }
    foreach($name in @("agentsql-linux-$Arch","agentsqlctl-linux-$Arch")){
       Copy-Item -LiteralPath (Join-Path $folder $name) -Destination (Join-Path $bin $name)
       & chmod 0755 (Join-Path $bin $name)
       if($LASTEXITCODE -ne 0){throw 'Verified hosted native executable could not be staged'}
    }
    Copy-Item -LiteralPath (Join-Path $agentsqlNativeAssemblyRepo 'scripts/install.sh') -Destination (Join-Path $dist 'install.sh')
    $nativeEvidence=[ordered]@{architecture=$Arch;machine=$receipt.nativeMachine;actualBuildRun=$receipt.runId;
      runAttempt=$receipt.runAttempt;source=$commit;archiveName=$archive;
      archiveSHA256=(Get-FileHash -LiteralPath (Join-Path $dist $archive)).Hash.ToLowerInvariant()}
    $hostedEvidence.Add($nativeEvidence)
    Write-Host "VERIFIED_HOSTED_NATIVE_STAGE_IMPORTED version=$version source=$commit arch=$Arch run=47848262178"
}

function docker {
    $call=@($args)
    if($call[0] -ceq 'run' -and $call -ccontains $rocky){
        $i=[Array]::IndexOf($call,$rocky)
        $p=[Array]::IndexOf($call,'--platform')
        if($p -lt 0 -or $call[$p+1] -cnotmatch '^linux/(amd64|arm64)$' -or $call[-2] -cne '-c'){throw 'Unexpected Rocky native build command'}
        $arch=$Matches[1]
        if($env:AGENTSQL_RELEASELAB_HOSTED_NATIVE){
            Import-VerifiedHostedNativeRelease $arch
            $global:LASTEXITCODE=0
            return
        }
        throw 'Reviewed hosted native artifacts are required'
    }
    if($call[0] -ceq 'run' -and $call -ccontains $syft){
        if($call -cnotcontains 'dir:/scan' -or $call -cnotcontains '--enrich=[]'){throw 'Unexpected pinned Syft scan scope'}
        $call=@('run','--network','none','--pull','never','--user',("$(id -u):$(id -g)"),'-e','SYFT_CHECK_FOR_APP_UPDATE=false') + @($call[1..($call.Count-1)])
    }
    if($call[0] -ceq 'buildx' -and $call[1] -ceq 'build' -and $call[-1] -ceq $agentsqlNativeAssemblyRepo){
        if($call -ccontains '--push'){throw 'Unsigned OCI preview publication is prohibited'}
        Bind-NativeImageContext
        $call[-1]=$agentsqlNativeAssemblyContext
    }
    if($call[0] -ceq 'buildx' -and $call[1] -ceq 'bake'){
        $fileIndex=[Array]::IndexOf($call,'--file')
        if($fileIndex -lt 0){throw 'Expected scoped local auxiliary OCI bake file'}
        $path=[IO.Path]::GetFullPath($call[$fileIndex+1])
        $evidence=Join-Path $agentsqlNativeAssemblyOutput 'evidence/images'
        if(-not $path.StartsWith($evidence+'/',[StringComparison]::Ordinal)){throw 'Auxiliary OCI output outside release evidence path'}
        $bake=Get-Content -LiteralPath $path -Raw|ConvertFrom-Json
        foreach($target in @($bake.target.demo,$bake.target.quickstart)){foreach($dest in $target.output){
            if(-not $dest.StartsWith('type=oci,dest=',[StringComparison]::Ordinal)){throw 'Expected local output only'}
        }}
        Bind-NativeImageContext
        $bake.target.demo.context=$agentsqlNativeAssemblyContext
        [IO.File]::WriteAllText($path,($bake|ConvertTo-Json -Depth 12)+[char]10)
        $call=@($call[0..1])+@("--allow=fs.read=$agentsqlNativeAssemblyContext","--allow=fs.read=$agentsqlNativeAssemblyRepo/deploy/quickstart/gateway","--allow=fs.write=$evidence")+@($call[2..($call.Count-1)])
    }
    & $dockerExe @call
    $global:LASTEXITCODE=$LASTEXITCODE
}
function Get-Command {
    [CmdletBinding()]
    param([string]$Name,[System.Management.Automation.CommandTypes]$CommandType='All')
    if($Name -ceq 'docker'){return Microsoft.PowerShell.Core\Get-Command /usr/bin/docker -CommandType Application}
    Microsoft.PowerShell.Core\Get-Command @PSBoundParameters
}
& $dockerExe pull $syft
if($LASTEXITCODE -ne 0){throw 'Could not pull the exact pinned Syft scanner before going offline'}
& (Join-Path $Repository 'scripts/release-dryrun.ps1') -ProductionPrepare -Version $Release -SourceDateEpoch $epochs[$Release] -OutputDirectory $Output -PublicKeyPath $TrustedPublicKey -ChatbiModelSource $ModelDirectory -PythonExecutable '/usr/bin/python3'
if($LASTEXITCODE -ne 0){throw 'Hosted exact production preparation failed'}
if($env:AGENTSQL_RELEASELAB_HOSTED_NATIVE){
    if($hostedEvidence.Count -ne 2){throw 'Both real native hosted builds must be imported'}
    $file=Join-Path $Output 'assets/provenance.json'
    $doc=Get-Content -LiteralPath $file -Raw|ConvertFrom-Json -AsHashtable
    $doc.builder.nativeBuilds=$hostedEvidence.ToArray()
    $doc.builder.nativeWorkflow='https://github.com/cuipengdba/agentsql/actions/runs/47848262178'
    [IO.File]::WriteAllText($file,($doc|ConvertTo-Json -Depth 16)+[char]10,[Text.UTF8Encoding]::new($false))
    . (Join-Path $Repository 'scripts/release-provenance.ps1')
    Assert-ReleaseProvenance -Directory (Join-Path $Output 'assets') -Repository $Repository -ReleaseVersion $Release -ExpectedCommit $commit -Mode Production
}
Write-Output "HOSTED_PRODUCTION_PREPARE=PASS version=$Release source=$commit"
