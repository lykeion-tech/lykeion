import { spawnSync } from 'node:child_process';
import {
  closeSync,
  cpSync,
  mkdirSync,
  mkdtempSync,
  existsSync,
  openSync,
  readdirSync,
  readFileSync,
  readSync,
  renameSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import { fileURLToPath, pathToFileURL } from 'node:url';
import path from 'node:path';
import os from 'node:os';
import { isIP } from 'node:net';
import { createHash } from 'node:crypto';
import { createRequire } from 'node:module';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');

export function desktopTarget(platform, arch) {
  // Windows runs the bundled Linux daemon inside WSL2, so it ships linux/amd64.
  if (platform === 'win32' && arch === 'x64')
    return { goos: 'linux', goarch: 'amd64', builder: ['--win', '--x64'] };
  if (!['darwin', 'linux'].includes(platform) || !['x64', 'arm64'].includes(arch))
    throw new Error('Unsupported desktop target');
  return {
    goos: platform,
    goarch: arch === 'x64' ? 'amd64' : 'arm64',
    builder: [platform === 'darwin' ? '--mac' : '--linux', `--${arch}`],
  };
}

export function desktopBuilderArgs(
  target,
  directory,
  signing,
  signingIntermediate,
  maintainer,
  windowsSigning,
) {
  return [
    'node_modules/electron-builder/cli.js',
    ...target.builder,
    ...(directory ? ['--dir'] : []),
    ...(maintainer ? [`--config.linux.maintainer=${maintainer}`] : []),
    ...macBuilderSigningArgs(signing, signingIntermediate),
    ...windowsBuilderSigningArgs(windowsSigning, signingIntermediate),
    '--config.publish.provider=github',
    '--config.publish.owner=lykeion-tech',
    '--config.publish.repo=lykeion',
    '--config.publish.releaseType=release',
    '--publish',
    'never',
  ];
}

// electron-builder writes latest-mac.yml for either Mac architecture, so the
// Intel feed is published under its own name and read by Intel apps.
export function macFeedRename(platform, arch) {
  return platform === 'darwin' && arch === 'x64' ? ['latest-mac.yml', 'latest-x64-mac.yml'] : null;
}

export function releaseOrigin(value = 'https://app.lykeion.tech') {
  let url;
  try {
    url = new URL(value);
  } catch {
    throw new Error('Invalid hosted release origin');
  }
  if (
    url.protocol !== 'https:' ||
    url.username ||
    url.password ||
    url.pathname !== '/' ||
    url.search ||
    url.hash ||
    url.hostname.replace(/\.$/, '') === 'localhost' ||
    url.hostname.replace(/\.$/, '').endsWith('.localhost') ||
    isIP(url.hostname.replace(/^\[|\]$/g, '')) !== 0
  )
    throw new Error('Invalid hosted release origin');
  return url.origin;
}

export function debianMaintainer(platform, args, value) {
  if (platform !== 'linux' || args.includes('--dir')) return undefined;
  if (
    typeof value !== 'string' ||
    value.length > 254 ||
    [...value].some((char) => char.charCodeAt(0) < 32 || char.charCodeAt(0) === 127) ||
    !/^[^<>\r\n]*[^<>\s]\s<[^\s<>@]+@[^\s<>@]+\.[^\s<>@]+>$/.test(value)
  )
    throw new Error('Set LYK_DEB_MAINTAINER to a public name and email');
  return value;
}

export function macSigningOptions(platform, input) {
  const identity = input.LYK_MAC_SIGNING_IDENTITY;
  const profile = input.APPLE_KEYCHAIN_PROFILE;
  const keychain = input.APPLE_KEYCHAIN;
  const hasControl = (value) => [...value].some((char) => char.charCodeAt(0) < 32);
  if (!identity && !profile && !keychain) return undefined;
  if (
    platform !== 'darwin' ||
    typeof identity !== 'string' ||
    !/^Developer ID Application: [^"]+ \([A-Z0-9]{10}\)$/.test(identity) ||
    hasControl(identity) ||
    (keychain && !profile) ||
    (profile && hasControl(profile)) ||
    (keychain && hasControl(keychain))
  )
    throw new Error('Invalid macOS signing or notarization configuration');
  return {
    identity,
    ...(profile ? { keychainProfile: profile } : {}),
    ...(keychain ? { keychain } : {}),
  };
}

export function macBuilderSigningArgs(signing, intermediate) {
  if (!signing) return [];
  if (intermediate) return ['--config.mac.identity=null'];
  return [
    '--config.forceCodeSigning=true',
    '--config.mac.signIgnore=/Contents/Resources/bin/lyk$',
    `--config.mac.notarize=${Boolean(signing.keychainProfile)}`,
  ];
}

const windowsSigningSettings = {
  endpoint: 'LYK_WIN_SIGN_ENDPOINT',
  codeSigningAccountName: 'LYK_WIN_SIGN_ACCOUNT',
  certificateProfileName: 'LYK_WIN_SIGN_PROFILE',
  publisherName: 'LYK_WIN_SIGN_PUBLISHER',
};
// Azure's EnvironmentCredential, which the TrustedSigning module uses.
const azureCredentials = ['AZURE_TENANT_ID', 'AZURE_CLIENT_ID', 'AZURE_CLIENT_SECRET'];

// Errors name the variables, never their values.
export function windowsSigningOptions(platform, input) {
  const keys = Object.values(windowsSigningSettings);
  const required = input.LYK_WIN_SIGN_REQUIRED === '1';
  if (input.LYK_WIN_ALLOW_UNSIGNED === '1') {
    if (required) throw new Error('Windows signing is required; refusing LYK_WIN_ALLOW_UNSIGNED');
    return undefined;
  }
  if (!required && keys.every((key) => !input[key])) return undefined;
  if (platform !== 'win32') throw new Error('Windows signing applies only to a win32 build');
  if (keys.every((key) => !input[key]))
    throw new Error(`Windows signing is required: set ${keys.join(', ')}`);
  if (keys.some((key) => typeof input[key] !== 'string' || !input[key]))
    throw new Error(`Windows signing is partly configured: set all of ${keys.join(', ')}`);
  if (azureCredentials.some((key) => !input[key]))
    throw new Error(`Windows signing needs ${azureCredentials.join(', ')}`);
  let endpoint;
  try {
    endpoint = new URL(input.LYK_WIN_SIGN_ENDPOINT);
  } catch {
    throw new Error('Invalid LYK_WIN_SIGN_ENDPOINT');
  }
  if (
    endpoint.protocol !== 'https:' ||
    !endpoint.hostname.endsWith('.codesigning.azure.net') ||
    endpoint.username ||
    endpoint.password ||
    endpoint.port ||
    endpoint.pathname !== '/' ||
    endpoint.search ||
    endpoint.hash
  )
    throw new Error('Invalid LYK_WIN_SIGN_ENDPOINT');
  for (const key of ['LYK_WIN_SIGN_ACCOUNT', 'LYK_WIN_SIGN_PROFILE'])
    if (!/^[A-Za-z0-9](?:[A-Za-z0-9-]{0,98}[A-Za-z0-9])?$/.test(input[key]))
      throw new Error(`Invalid ${key}`);
  const publisher = input.LYK_WIN_SIGN_PUBLISHER;
  if (
    publisher.length > 256 ||
    publisher.trim() !== publisher ||
    [...publisher].some((char) => char.charCodeAt(0) < 32 || char.charCodeAt(0) === 127)
  )
    throw new Error('Invalid LYK_WIN_SIGN_PUBLISHER');
  return Object.fromEntries(
    Object.entries(windowsSigningSettings).map(([option, key]) => [option, input[key]]),
  );
}

export function windowsBuilderSigningArgs(signing, intermediate) {
  if (!signing || intermediate) return [];
  return [
    '--config.forceCodeSigning=true',
    ...Object.entries(signing).map(
      ([option, value]) => `--config.win.azureSignOptions.${option}=${value}`,
    ),
    // Smart App Control checks the DLLs and native modules an app loads, too.
    '--config.win.signExts=.dll',
    '--config.win.signExts=.node',
  ];
}

// Smart App Control checks every PE file Windows loads, whatever its name.
export function portableExecutables(directory) {
  const found = [];
  for (const entry of readdirSync(directory, { withFileTypes: true })) {
    const file = path.join(directory, entry.name);
    if (entry.isDirectory()) found.push(...portableExecutables(file));
    else if (entry.isFile()) {
      const header = Buffer.alloc(2);
      const fd = openSync(file, 'r');
      try {
        if (readSync(fd, header, 0, 2, 0) === 2 && header.toString('latin1') === 'MZ')
          found.push(file);
      } finally {
        closeSync(fd);
      }
    }
  }
  return found;
}

// electron-builder signs the app, elevate.exe, the uninstaller and the installer, but
// not the NSIS plugin DLLs the installer unpacks into $PLUGINSDIR. This signs them the
// way electron-builder's Azure signing does, before makensis embeds them.
export function trustedSigningScript(signing, files) {
  if (!files.length) throw new Error('No NSIS plugins to sign');
  const quote = (value) => `'${String(value).replace(/'/g, "''")}'`;
  const params = [
    ['Endpoint', signing.endpoint],
    ['CodeSigningAccountName', signing.codeSigningAccountName],
    ['CertificateProfileName', signing.certificateProfileName],
    ['TimestampRfc3161', 'http://timestamp.acs.microsoft.com'],
    ['TimestampDigest', 'SHA256'],
    ['FileDigest', 'SHA256'],
  ]
    .map(([name, value]) => `-${name} ${quote(value)}`)
    .join(' ');
  return [
    "$ErrorActionPreference = 'Stop'",
    'try { Install-PackageProvider -Name NuGet -MinimumVersion 2.8.5.201 -Force -Scope CurrentUser | Out-Null } catch {}',
    'Install-Module -Name TrustedSigning -MinimumVersion 0.5.0 -Force -Repository PSGallery -Scope CurrentUser',
    `foreach ($file in @(${files.map(quote).join(', ')})) {`,
    `  Invoke-TrustedSigning ${params} -Files $file`,
    '  $signature = Get-AuthenticodeSignature -LiteralPath $file',
    '  if ($signature.Status -ne \'Valid\' -or $null -eq $signature.TimeStamperCertificate) { throw "Signing failed: $file" }',
    '}',
  ].join('\n');
}

// The 32-bit Unicode plugins are the ones electron-builder's NSIS script loads.
export function nsisPluginDirectories(nsis, resources) {
  return [
    path.join(nsis, 'Plugins', 'x86-unicode'),
    path.join(resources, 'plugins', 'x86-unicode'),
  ];
}

export function nsisToolsetEnvironment(nsis, resources) {
  return { ELECTRON_BUILDER_NSIS_DIR: nsis, ELECTRON_BUILDER_NSIS_RESOURCES_DIR: resources };
}

async function signedNsisToolsets(source, temp, signing, env) {
  const toolsets = createRequire(path.join(source, 'package.json'))(
    'app-builder-lib/out/toolsets/windows',
  );
  const makensis = await toolsets.getMakeNsisPath(undefined, undefined);
  if (!makensis.env?.NSISDIR) throw new Error('Unexpected NSIS toolset');
  const nsis = path.join(temp, 'nsis');
  const resources = path.join(temp, 'nsis-resources');
  cpSync(makensis.env.NSISDIR, nsis, { recursive: true });
  cpSync(await toolsets.getNsisPluginsPath(undefined, undefined), path.join(resources, 'plugins'), {
    recursive: true,
  });
  const files = nsisPluginDirectories(nsis, resources).flatMap((directory) =>
    portableExecutables(directory),
  );
  run(
    'powershell.exe',
    ['-NoProfile', '-NonInteractive', '-Command', trustedSigningScript(signing, files)],
    {
      env,
    },
  );
  return nsisToolsetEnvironment(nsis, resources);
}

export function safeBuildEnvironment(input, platform) {
  const env = {};
  for (const key of [
    'PATH',
    'HOME',
    'TMPDIR',
    'USER',
    'LOGNAME',
    'GOCACHE',
    'GOPATH',
    'SYSTEMROOT',
    'WINDIR',
    // Windows: Go's cache and home, temp folders, and what npm.cmd needs.
    'LOCALAPPDATA',
    'APPDATA',
    'USERPROFILE',
    'TEMP',
    'TMP',
    'COMSPEC',
    'PATHEXT',
  ]) {
    if (input[key]) env[key] = input[key];
  }
  if (platform === 'win32')
    for (const key of [
      ...azureCredentials,
      // PowerShell and PowerShellGet, which install and run the signing module.
      'ProgramFiles',
      'ProgramFiles(x86)',
      'ProgramW6432',
      'ProgramData',
      'ALLUSERSPROFILE',
      'CommonProgramFiles',
      'PSModulePath',
      'SystemDrive',
      'HOMEDRIVE',
      'HOMEPATH',
      'PUBLIC',
    ])
      if (input[key]) env[key] = input[key];
  env.GOENV = 'off';
  return env;
}

function recoverOutput(output) {
  const parent = path.dirname(output);
  mkdirSync(parent, { recursive: true });
  const backup = `${output}.previous`;
  if (existsSync(backup)) {
    if (existsSync(output)) rmSync(backup, { recursive: true, force: true });
    else renameSync(backup, output);
  }
}

export function replaceOutput(source, output) {
  recoverOutput(output);
  const parent = path.dirname(output);
  const backup = `${output}.previous`;
  const staging = mkdtempSync(path.join(parent, '.desktop-stage-'));
  let movedOld = false;
  try {
    cpSync(source, staging, { recursive: true, verbatimSymlinks: true });
    try {
      renameSync(output, backup);
      movedOld = true;
    } catch (error) {
      if (error.code !== 'ENOENT') throw error;
    }
    try {
      renameSync(staging, output);
    } catch (error) {
      if (movedOld) renameSync(backup, output);
      movedOld = false;
      throw error;
    }
    if (movedOld) rmSync(backup, { recursive: true, force: true });
  } finally {
    rmSync(staging, { recursive: true, force: true });
  }
}

export function extractTrackedSnapshot(repo, destination) {
  mkdirSync(destination, { recursive: true });
  const tarball = path.join(path.dirname(destination), `${path.basename(destination)}.tar`);
  try {
    run('git', ['-C', repo, 'archive', '--format=tar', `--output=${tarball}`, 'HEAD']);
    // Relative: GNU tar, which Git for Windows puts on PATH, reads `C:` as a remote host.
    run('tar', ['-xf', path.relative(destination, tarball)], { cwd: destination });
  } finally {
    rmSync(tarball, { force: true });
  }
}

export function verifyArchive(archive, expected, hostedOrigin, asar, sep = path.sep) {
  // asar looks entries up by the host's separator.
  const read = (name) => asar.extractFile(archive, name.split('/').join(sep));
  asar.uncache(archive);
  // asar joins entries with the host's separator, a backslash on Windows.
  const entries = asar.listPackage(archive).map((entry) => entry.replaceAll('\\', '/'));
  for (const file of [
    '/apps/desktop/out/main.js',
    '/apps/desktop/out/preload.cjs',
    '/apps/desktop/out/desktop-user-data.js',
    '/apps/desktop/out/electron-updater.cjs',
    '/apps/desktop/out/desktop-build.json',
    '/apps/desktop/out/desktop-hosted-origin.txt',
    '/dist/dashboard/index.html',
  ]) {
    if (!entries.includes(file)) throw new Error(`Missing packaged asset: ${file}`);
  }
  if (
    entries.some(
      (entry) =>
        /(^|\/)(?:node_modules|\.env(?:\.|$)|[^/]+\.env$)/i.test(entry) ||
        entry === '/apps/desktop/out/lyk',
    )
  )
    throw new Error('Unexpected packaged file');
  const manifest = JSON.parse(read('apps/desktop/out/desktop-build.json').toString());
  if (JSON.stringify(manifest) !== JSON.stringify(expected))
    throw new Error('Package metadata mismatch');
  for (const [name, expectedHash] of [['electron-updater.cjs', expected.updaterSHA256]]) {
    const actual = createHash('sha256')
      .update(read(`apps/desktop/out/${name}`))
      .digest('hex');
    if (typeof expectedHash !== 'string' || actual !== expectedHash)
      throw new Error('Packaged updater mismatch');
  }
  if (read('apps/desktop/out/desktop-hosted-origin.txt').toString() !== hostedOrigin)
    throw new Error('Packaged server origin mismatch');
  for (const entry of entries.filter(
    (item) => item.startsWith('/dist/dashboard/') && item.endsWith('.js'),
  )) {
    const content = read(entry.slice(1)).toString('utf8');
    if (
      ['http://127.0.0.1:8080', 'http://127.0.0.1:1430', 'http://localhost:1430'].some((value) =>
        content.includes(value),
      )
    )
      throw new Error('Development endpoint in packaged dashboard');
  }
}

export function verifyGoBuild(info, commit, goos, goarch) {
  const lines = new Set(info.split(/\r?\n/).map((line) => line.trim()));
  for (const expected of [
    `build\tGOOS=${goos}`,
    `build\tGOARCH=${goarch}`,
    `build\tvcs.revision=${commit}`,
    'build\tvcs.modified=false',
  ]) {
    if (!lines.has(expected))
      throw new Error('Built daemon does not match release source and target');
  }
}

function digest(file) {
  return createHash('sha256').update(readFileSync(file)).digest('hex');
}

export function verifyBundledBinary(built, bundled) {
  if (digest(built) !== digest(bundled))
    throw new Error('Bundled daemon differs from verified build');
}

function run(command, args, options = {}) {
  const result = spawnSync(command, args, { cwd: root, stdio: 'inherit', ...options });
  if (result.error) throw result.error;
  if (result.status !== 0) throw new Error(`${command} exited with status ${result.status}`);
  return result.stdout?.toString().trim();
}

// Windows has only npm.cmd, which Node starts only through a shell that would
// split paths with spaces; Node runs npm's own script there instead.
function npm(args, options) {
  if (process.platform !== 'win32') return run('npm', args, options);
  const cli = path.join(path.dirname(process.execPath), 'node_modules/npm/bin/npm-cli.js');
  return run(process.execPath, [cli, ...args], options);
}

function revision() {
  if (run('git', ['status', '--porcelain', '--untracked-files=all'], { stdio: 'pipe' }))
    throw new Error('Desktop packages require a clean source checkout');
  return run('git', ['rev-parse', 'HEAD'], { stdio: 'pipe' });
}

async function main() {
  const input = process.argv.slice(2);
  const lockedCommit = input[0] === '--locked-build' ? input[1] : undefined;
  const [platform = process.platform, arch = process.arch, ...args] = lockedCommit
    ? input.slice(2)
    : input;
  if (args.some((arg) => arg !== '--dir')) throw new Error('Unsupported packaging option');
  const target = desktopTarget(platform, arch);
  const hostedOrigin = releaseOrigin(process.env.LYK_HOSTED_API_URL);
  const maintainer = debianMaintainer(platform, args, process.env.LYK_DEB_MAINTAINER);
  const signing = macSigningOptions(platform, process.env);
  if (signing && process.platform !== 'darwin')
    throw new Error('macOS signing requires a macOS host');
  const windowsSigning = windowsSigningOptions(platform, process.env);
  if (windowsSigning && process.platform !== 'win32')
    throw new Error('Windows signing requires a Windows host');
  const commit = revision();
  const version = JSON.parse(readFileSync(path.join(root, 'package.json'), 'utf8')).version;
  if (typeof version !== 'string' || !/^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/.test(version))
    throw new Error('Desktop package requires an explicit version');
  const output = path.join(root, 'dist/desktop-release', commit, `${platform}-${arch}`);
  const env = safeBuildEnvironment(process.env);
  env.CSC_IDENTITY_AUTO_DISCOVERY = 'false';
  // The Azure credentials reach only the lock helper, which passes them to the locked
  // build; there only electron-builder and the NSIS plugin signing receive them.
  const builderEnv = () => ({ ...safeBuildEnvironment(process.env, platform), ...env });
  if (!lockedCommit) {
    mkdirSync(path.dirname(output), { recursive: true });
    const helperDirectory = mkdtempSync(path.join(os.tmpdir(), 'lykeion-package-lock-'));
    try {
      const helper = path.join(helperDirectory, process.platform === 'win32' ? 'lock.exe' : 'lock');
      run(
        'go',
        [
          'build',
          '-o',
          helper,
          path.join(
            root,
            process.platform === 'win32'
              ? 'scripts/desktop-package-lock-windows.go'
              : 'scripts/desktop-package-lock.go',
          ),
        ],
        { env },
      );
      run(
        helper,
        [
          `${output}.lock`,
          process.execPath,
          fileURLToPath(import.meta.url),
          '--locked-build',
          commit,
          platform,
          arch,
          ...args,
        ],
        {
          env: {
            ...builderEnv(),
            LYK_HOSTED_API_URL: hostedOrigin,
            ...(maintainer ? { LYK_DEB_MAINTAINER: maintainer } : {}),
            ...(signing
              ? {
                  LYK_MAC_SIGNING_IDENTITY: signing.identity,
                  ...(signing.keychainProfile
                    ? { APPLE_KEYCHAIN_PROFILE: signing.keychainProfile }
                    : {}),
                  ...(signing.keychain ? { APPLE_KEYCHAIN: signing.keychain } : {}),
                }
              : {}),
            ...(windowsSigning
              ? {
                  LYK_WIN_SIGN_ENDPOINT: windowsSigning.endpoint,
                  LYK_WIN_SIGN_ACCOUNT: windowsSigning.codeSigningAccountName,
                  LYK_WIN_SIGN_PROFILE: windowsSigning.certificateProfileName,
                  LYK_WIN_SIGN_PUBLISHER: windowsSigning.publisherName,
                }
              : {}),
          },
        },
      );
    } finally {
      rmSync(helperDirectory, { recursive: true, force: true });
    }
    return;
  }
  if (lockedCommit !== commit)
    throw new Error('Source changed while waiting for desktop packaging lock');
  const temp = mkdtempSync(path.join(os.tmpdir(), 'lykeion-desktop-release-'));
  const source = path.join(temp, 'source');
  try {
    recoverOutput(output);
    extractTrackedSnapshot(root, source);
    if (JSON.parse(readFileSync(path.join(source, 'package.json'), 'utf8')).version !== version)
      throw new Error('Desktop package version differs from source snapshot');
    // Go discovers this VCS marker; Git is directed at the selected revision and isolated source tree.
    mkdirSync(path.join(source, '.git'));
    const gitDir = run('git', ['rev-parse', '--absolute-git-dir'], { stdio: 'pipe' });
    const userConfig = path.join(temp, 'npm-user-config');
    const globalConfig = path.join(temp, 'npm-global-config');
    writeFileSync(userConfig, '');
    writeFileSync(globalConfig, '');
    npm(
      [
        'ci',
        '--ignore-scripts',
        '--no-audit',
        '--no-fund',
        `--userconfig=${userConfig}`,
        `--globalconfig=${globalConfig}`,
      ],
      { cwd: source, env },
    );
    const asar = createRequire(path.join(source, 'package.json'))('@electron/asar');
    npm(['run', 'build'], { cwd: source, env: { ...env, LYK_API_URL: hostedOrigin } });
    run('node', ['scripts/desktop-dev.mjs', '--build-only'], {
      cwd: source,
      env: {
        ...env,
        LYK_HOSTED_API_URL: hostedOrigin,
        GOOS: target.goos,
        GOARCH: target.goarch,
        CGO_ENABLED: '0',
        GIT_DIR: gitDir,
        GIT_WORK_TREE: source,
      },
    });
    verifyGoBuild(
      run('go', ['version', '-m', path.join(source, 'apps/desktop/out/lyk')], {
        stdio: 'pipe',
        env,
      }),
      commit,
      target.goos,
      target.goarch,
    );
    if (signing) {
      const identities = run('security', ['find-identity', '-v', '-p', 'codesigning'], {
        stdio: 'pipe',
        env,
      });
      if (!identities.split('\n').some((line) => line.trim().endsWith(`"${signing.identity}"`)))
        throw new Error('The requested Developer ID Application identity is not available');
      run(
        'codesign',
        [
          '--force',
          '--sign',
          signing.identity,
          '--options',
          'runtime',
          '--timestamp',
          path.join(source, 'apps/desktop/out/lyk'),
        ],
        { env },
      );
      run('codesign', ['--verify', '--strict', path.join(source, 'apps/desktop/out/lyk')], { env });
      env.CSC_NAME = signing.identity.slice('Developer ID Application: '.length);
      env.CSC_IDENTITY_AUTO_DISCOVERY = 'true';
      if (signing.keychainProfile) env.APPLE_KEYCHAIN_PROFILE = signing.keychainProfile;
      if (signing.keychain) env.APPLE_KEYCHAIN = signing.keychain;
    }
    if (revision() !== commit) throw new Error('Source changed while building desktop package');
    const manifest = {
      version,
      commit,
      platform,
      arch,
      daemonSHA256: digest(path.join(source, 'apps/desktop/out/lyk')),
      updaterSHA256: digest(path.join(source, 'apps/desktop/out/electron-updater.cjs')),
    };
    writeFileSync(
      path.join(source, 'apps/desktop/out/desktop-build.json'),
      JSON.stringify(manifest),
    );
    run(
      'node',
      desktopBuilderArgs(target, true, signing, !args.includes('--dir'), undefined, windowsSigning),
      { cwd: source, env: builderEnv() },
    );
    const unpacked =
      platform === 'darwin'
        ? `mac${arch === 'arm64' ? '-arm64' : ''}/Lykeion.app/Contents/Resources`
        : platform === 'win32'
          ? 'win-unpacked/resources'
          : `linux${arch === 'arm64' ? '-arm64' : ''}-unpacked/resources`;
    const resources = path.join(source, 'dist/desktop-release', unpacked);
    verifyArchive(path.join(resources, 'app.asar'), manifest, hostedOrigin, asar);
    verifyBundledBinary(path.join(source, 'apps/desktop/out/lyk'), path.join(resources, 'bin/lyk'));
    verifyGoBuild(
      run('go', ['version', '-m', path.join(resources, 'bin/lyk')], { stdio: 'pipe', env }),
      commit,
      target.goos,
      target.goarch,
    );
    if (!args.includes('--dir')) {
      const nsisEnv = windowsSigning
        ? await signedNsisToolsets(source, temp, windowsSigning, builderEnv())
        : {};
      run('node', desktopBuilderArgs(target, false, signing, false, maintainer, windowsSigning), {
        cwd: source,
        env: { ...builderEnv(), ...nsisEnv },
      });
      verifyArchive(path.join(resources, 'app.asar'), manifest, hostedOrigin, asar);
      verifyBundledBinary(
        path.join(source, 'apps/desktop/out/lyk'),
        path.join(resources, 'bin/lyk'),
      );
    }
    if (signing) {
      const app = path.dirname(path.dirname(resources));
      run('codesign', ['--verify', '--deep', '--strict', app], { env });
      if (signing.keychainProfile) run('xcrun', ['stapler', 'validate', app], { env });
    }
    const rename = macFeedRename(platform, arch);
    if (rename && !args.includes('--dir')) {
      const release = path.join(source, 'dist/desktop-release');
      renameSync(path.join(release, rename[0]), path.join(release, rename[1]));
    }
    replaceOutput(path.join(source, 'dist/desktop-release'), output);
  } finally {
    rmSync(temp, { recursive: true, force: true });
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  if (process.argv[2] === '--replace-output' && process.argv.length === 5)
    replaceOutput(process.argv[3], process.argv[4]);
  else if (process.argv[2] === '--recover-output' && process.argv.length === 4)
    recoverOutput(process.argv[3]);
  else await main();
}
