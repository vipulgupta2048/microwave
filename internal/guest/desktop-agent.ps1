# Runs in the logged-in desktop session (logon scheduled task). SSH sessions
# live in a non-interactive window station and cannot open windows, read
# the desktop's UI or use its clipboard, so the host drops request files
# here and this agent acts in the real session:
#   C:\box\launch\<id>.json  {"host":"wt"|"conhost","command":"...","cwd":"..."}
#                             or {"type":"clipboard"} -> <id>.clip
#     answered with <id>.started (the launched pid, or 0), or <id>.error.
#   C:\box\launch\<id>.req   base64 of a JSON request {"op":"tree"|"act"|"ocr"|"clipboard-set",...}
#     answered with <id>.reply: {"ok":true,"result":...} or {"ok":false,"error":"..."}.
#     Base64, so the host can write it with cmd's echo in one cheap SSH call.
# Only files written by the agent account are honoured (the dir is ACL'd
# by setup.ps1 to agent + Administrators).
# At start it writes agent.ver ("<sha256 of this file> <pid>"), so the host
# can tell that the running agent is the one it ships.
$ErrorActionPreference = 'Stop'
$dir = 'C:\box\launch'
New-Item -ItemType Directory -Force -Path $dir | Out-Null
$self = (Get-FileHash -Algorithm SHA256 -LiteralPath $PSCommandPath).Hash.ToLower()
Set-Content -Encoding ascii -Path "$dir\agent.ver" -Value "$self $PID"

function Start-Request($file) {
	$request = Get-Content -Raw $file.FullName | ConvertFrom-Json
	$id = $file.BaseName
	# {"type":"clipboard"}: the desktop session's clipboard (SSH sessions
	# have their own, empty one), written UTF-8 to <id>.clip.
	if ($request.type -eq 'clipboard') {
		$text = Get-Clipboard -Raw
		if ($null -eq $text) { $text = '' }
		[IO.File]::WriteAllText("$dir\$id.clip", $text)
		Set-Content -Encoding ascii -Path "$dir\$id.started" -Value 0
		return
	}
	$cwd = if ($request.cwd) { $request.cwd } else { $env:USERPROFILE }
	if ($request.host -eq 'wt') {
		$process = Start-Process -PassThru -FilePath 'wt.exe' -ArgumentList @('-w', 'new', '-d', $cwd, 'cmd.exe', '/k', $request.command)
	} else {
		$process = Start-Process -PassThru -FilePath 'conhost.exe' -WorkingDirectory $cwd -ArgumentList @('cmd.exe', '/k', $request.command)
	}
	Set-Content -Encoding ascii -Path "$dir\$id.started" -Value $process.Id
}

# ---- UI Automation, compiled on the first UI request ----
# The walk runs in C#: fetching properties element by element from
# PowerShell is far slower. Every property comes from one cache request per
# element. The elements of the last snapshots stay cached, so a click acts on
# exactly the element a find returned.
$uiSource = @'
using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.Runtime.InteropServices;
using System.Text;
using System.Threading;
using System.Windows;
using System.Windows.Automation;

public static class BoxUi {
	[DllImport("user32.dll")] static extern IntPtr GetForegroundWindow();
	[DllImport("user32.dll")] static extern int GetSystemMetrics(int index);
	[DllImport("user32.dll")] static extern bool SetProcessDpiAwarenessContext(IntPtr value);

	static readonly Dictionary<long, List<AutomationElement>> snapshots = new Dictionary<long, List<AutomationElement>>();
	// Snapshot numbers start at the time (ms since 1970), so a restarted
	// agent never reuses one: an old ref fails as stale instead of
	// acting on another element.
	static long lastSnapshot = (DateTime.UtcNow.Ticks - new DateTime(1970, 1, 1, 0, 0, 0, DateTimeKind.Utc).Ticks) / TimeSpan.TicksPerMillisecond;
	const int keepSnapshots = 8;

	// Per-monitor aware, so bounds are physical pixels. If the call fails
	// the process stays unaware and bounds and the screen size are both
	// logical: either way they share one space, which the host scales.
	public static void Init() {
		try { SetProcessDpiAwarenessContext(new IntPtr(-4)); } catch (Exception) { }
	}

	static string Screen() {
		return "[" + GetSystemMetrics(0) + "," + GetSystemMetrics(1) + "]";
	}

	static CacheRequest Request() {
		var request = new CacheRequest();
		request.TreeScope = TreeScope.Element;
		request.AutomationElementMode = AutomationElementMode.Full;
		AutomationProperty[] properties = {
			AutomationElement.NameProperty, AutomationElement.ControlTypeProperty,
			AutomationElement.AutomationIdProperty, AutomationElement.ClassNameProperty,
			AutomationElement.BoundingRectangleProperty, AutomationElement.ClickablePointProperty,
			AutomationElement.IsEnabledProperty, AutomationElement.HasKeyboardFocusProperty,
			AutomationElement.IsOffscreenProperty, AutomationElement.ProcessIdProperty,
			AutomationElement.IsInvokePatternAvailableProperty, AutomationElement.IsTogglePatternAvailableProperty,
			AutomationElement.IsSelectionItemPatternAvailableProperty, AutomationElement.IsExpandCollapsePatternAvailableProperty,
			AutomationElement.IsValuePatternAvailableProperty, ValuePattern.ValueProperty,
			TogglePattern.ToggleStateProperty, SelectionItemPattern.IsSelectedProperty,
		};
		foreach (var property in properties) request.Add(property);
		return request;
	}

	// RunLimited runs work on its own MTA thread: a hung app can block a UI
	// Automation call, and the agent must keep answering.
	// Abandoned is set once RunLimited has given up on its work, so a worker
	// that finally gets an answer from a hung app does not then act on it.
	class Abandoned { public volatile bool Set; }

	static string RunLimited(Func<string> work, int limitMs) {
		return RunLimited(abandoned => work(), limitMs);
	}

	static string RunLimited(Func<Abandoned, string> work, int limitMs) {
		string result = null;
		Exception failure = null;
		var abandoned = new Abandoned();
		var thread = new Thread(() => {
			try { result = work(abandoned); } catch (Exception e) { failure = e; }
		});
		thread.IsBackground = true;
		thread.SetApartmentState(ApartmentState.MTA);
		thread.Start();
		if (!thread.Join(limitMs)) {
			abandoned.Set = true;
			throw new TimeoutException("UI Automation did not answer in " + (limitMs / 1000) + "s (an app may be hung)");
		}
		if (failure != null) throw failure;
		return result;
	}

	public static string Snapshot(string scope, string window, int maxDepth, int maxNodes, bool all, int budgetMs) {
		return RunLimited(() => Walk(scope, window, maxDepth, maxNodes, all, budgetMs), budgetMs + 10000);
	}

	static AutomationElement Root(string scope, string window, CacheRequest request) {
		if (!string.IsNullOrEmpty(window)) return FindWindow(window, request);
		if (scope == "desktop") return AutomationElement.RootElement.GetUpdatedCache(request);
		var handle = GetForegroundWindow();
		// Never widen a foreground request to the whole desktop: a click
		// meant for the active window must not reach a background one.
		if (handle == IntPtr.Zero) throw new InvalidOperationException("there is no foreground window right now; name a window or walk the desktop");
		return AutomationElement.FromHandle(handle).GetUpdatedCache(request);
	}

	static AutomationElement FindWindow(string title, CacheRequest request) {
		var names = new List<string>();
		var walker = TreeWalker.ControlViewWalker;
		for (var child = walker.GetFirstChild(AutomationElement.RootElement, request); child != null; child = walker.GetNextSibling(child, request)) {
			var name = child.Cached.Name ?? "";
			if (name.IndexOf(title, StringComparison.OrdinalIgnoreCase) >= 0) return child;
			if (name != "") names.Add(Quote(name));
		}
		throw new ArgumentException("no window titled like " + Quote(title) + "; open windows: " + string.Join(", ", names));
	}

	static string Walk(string scope, string window, int maxDepth, int maxNodes, bool all, int budgetMs) {
		var clock = Stopwatch.StartNew();
		var request = Request();
		var walker = TreeWalker.ControlViewWalker;
		var elements = new List<AutomationElement>();
		var nodes = new StringBuilder();
		var truncated = false;
		var stack = new Stack<KeyValuePair<AutomationElement, int[]>>();
		stack.Push(new KeyValuePair<AutomationElement, int[]>(Root(scope, window, request), new[] { -1, 0 }));
		while (stack.Count > 0) {
			if (elements.Count >= maxNodes || clock.ElapsedMilliseconds > budgetMs) { truncated = true; break; }
			var top = stack.Pop();
			var element = top.Key;
			int parent = top.Value[0], depth = top.Value[1];
			if (!all && depth > 0 && true.Equals(Cached(element, AutomationElement.IsOffscreenProperty))) continue;
			var index = elements.Count;
			elements.Add(element);
			if (index > 0) nodes.Append(',');
			Node(nodes, element, parent, depth);
			if (depth >= maxDepth) continue;
			var children = new List<AutomationElement>();
			try {
				for (var child = walker.GetFirstChild(element, request); child != null; child = walker.GetNextSibling(child, request)) children.Add(child);
			} catch (ElementNotAvailableException) { }
			for (var i = children.Count - 1; i >= 0; i--) stack.Push(new KeyValuePair<AutomationElement, int[]>(children[i], new[] { index, depth + 1 }));
		}
		var b = new StringBuilder();
		b.Append("{\"snapshot\":").Append(Remember(elements)).Append(",\"screen\":").Append(Screen());
		b.Append(",\"foreground\":").Append(Quote(ForegroundName()));
		b.Append(",\"truncated\":").Append(truncated ? "true" : "false");
		b.Append(",\"ms\":").Append(clock.ElapsedMilliseconds);
		b.Append(",\"nodes\":[").Append(nodes).Append("]}");
		return b.ToString();
	}

	static string ForegroundName() {
		try {
			var handle = GetForegroundWindow();
			if (handle == IntPtr.Zero) return "";
			return AutomationElement.FromHandle(handle).Current.Name ?? "";
		} catch (Exception) { return ""; }
	}

	static long Remember(List<AutomationElement> elements) {
		lock (snapshots) {
			lastSnapshot++;
			snapshots[lastSnapshot] = elements;
			snapshots.Remove(lastSnapshot - keepSnapshots);
			return lastSnapshot;
		}
	}

	static object Cached(AutomationElement element, AutomationProperty property) {
		try {
			var value = element.GetCachedPropertyValue(property, true);
			if (value == AutomationElement.NotSupported) return null;
			return value;
		} catch (Exception) { return null; }
	}

	// Node writes one element with short keys (the host maps them):
	// p parent, d depth, r role, n name, a automation id, c class, v value,
	// b bounds [x,y,w,h], k clickable point, e enabled, f focused,
	// o offscreen, s selected, t toggle state, x available actions.
	static void Node(StringBuilder b, AutomationElement element, int parent, int depth) {
		b.Append("{\"p\":").Append(parent).Append(",\"d\":").Append(depth);
		var type = Cached(element, AutomationElement.ControlTypeProperty) as ControlType;
		var role = type == null ? "unknown" : type.ProgrammaticName.Replace("ControlType.", "").ToLowerInvariant();
		b.Append(",\"r\":").Append(Quote(role));
		Text(b, "n", Cached(element, AutomationElement.NameProperty));
		Text(b, "a", Cached(element, AutomationElement.AutomationIdProperty));
		Text(b, "c", Cached(element, AutomationElement.ClassNameProperty));
		Text(b, "v", Cached(element, ValuePattern.ValueProperty));
		var bounds = Cached(element, AutomationElement.BoundingRectangleProperty);
		if (bounds is Rect && !((Rect)bounds).IsEmpty) {
			var r = (Rect)bounds;
			b.Append(",\"b\":[").Append(Num(r.X)).Append(',').Append(Num(r.Y)).Append(',').Append(Num(r.Width)).Append(',').Append(Num(r.Height)).Append(']');
		}
		var point = Cached(element, AutomationElement.ClickablePointProperty);
		if (point is Point && IsFinite((Point)point)) {
			b.Append(",\"k\":[").Append(Num(((Point)point).X)).Append(',').Append(Num(((Point)point).Y)).Append(']');
		}
		Flag(b, "e", Cached(element, AutomationElement.IsEnabledProperty));
		Flag(b, "f", Cached(element, AutomationElement.HasKeyboardFocusProperty));
		Flag(b, "o", Cached(element, AutomationElement.IsOffscreenProperty));
		Flag(b, "s", Cached(element, SelectionItemPattern.IsSelectedProperty));
		var toggle = Cached(element, TogglePattern.ToggleStateProperty);
		if (toggle is ToggleState) b.Append(",\"t\":").Append(Quote(toggle.ToString().ToLowerInvariant()));
		var pid = Cached(element, AutomationElement.ProcessIdProperty);
		if (pid is int) b.Append(",\"pid\":").Append((int)pid);
		var actions = new List<string>();
		if (true.Equals(Cached(element, AutomationElement.IsInvokePatternAvailableProperty))) actions.Add("\"invoke\"");
		if (true.Equals(Cached(element, AutomationElement.IsTogglePatternAvailableProperty))) actions.Add("\"toggle\"");
		if (true.Equals(Cached(element, AutomationElement.IsSelectionItemPatternAvailableProperty))) actions.Add("\"select\"");
		if (true.Equals(Cached(element, AutomationElement.IsExpandCollapsePatternAvailableProperty))) actions.Add("\"expand\"");
		if (true.Equals(Cached(element, AutomationElement.IsValuePatternAvailableProperty))) actions.Add("\"value\"");
		if (actions.Count > 0) b.Append(",\"x\":[").Append(string.Join(",", actions)).Append(']');
		b.Append('}');
	}

	static bool IsFinite(Point point) {
		return !double.IsNaN(point.X) && !double.IsInfinity(point.X) && !double.IsNaN(point.Y) && !double.IsInfinity(point.Y);
	}

	static void Text(StringBuilder b, string key, object value) {
		var text = value as string;
		if (string.IsNullOrEmpty(text)) return;
		if (text.Length > 2000) text = text.Substring(0, 2000);
		b.Append(",\"").Append(key).Append("\":").Append(Quote(text));
	}

	static void Flag(StringBuilder b, string key, object value) {
		if (value is bool) b.Append(",\"").Append(key).Append("\":").Append((bool)value ? "true" : "false");
	}

	static string Num(double value) {
		return Math.Round(value, 1).ToString(CultureInfo.InvariantCulture);
	}

	public static string Quote(string text) {
		var b = new StringBuilder("\"");
		foreach (var c in text ?? "") {
			if (c == '"' || c == '\\') { b.Append('\\').Append(c); continue; }
			if (c < 0x20 || c == 0x2028 || c == 0x2029) { b.Append("\\u").Append(((int)c).ToString("x4")); continue; }
			b.Append(c);
		}
		return b.Append('"').ToString();
	}

	// Act acts on element index of a snapshot. "click" uses a UI Automation
	// pattern (invoke, toggle, select, expand/collapse) when the element has
	// one, else returns the point for the host to click with the real mouse;
	// "point" always returns the point; "focus" sets keyboard focus.
	public static string Act(long snapshot, int index, string action, int waitMs) {
		List<AutomationElement> elements;
		lock (snapshots) {
			if (!snapshots.TryGetValue(snapshot, out elements) || index < 0 || index >= elements.Count) {
				throw new ArgumentException("element " + snapshot + "." + index + " is no longer cached; find it again");
			}
		}
		var element = elements[index];
		return RunLimited(abandoned => ActOn(element, action, waitMs, abandoned), waitMs + 10000);
	}

	static string ActOn(AutomationElement element, string action, int waitMs, Abandoned abandoned) {
		if (action == "focus") {
			element.SetFocus();
			return "{\"method\":\"focus\",\"screen\":" + Screen() + "}";
		}
		if (action != "click") return PointOf(element);
		string name;
		var run = PatternAction(element, out name);
		if (run == null) return PointOf(element);
		if (abandoned.Set) throw new TimeoutException("the app answered too late; the action was not sent");
		return Perform(name, run, waitMs);
	}

	static Action PatternAction(AutomationElement element, out string name) {
		object pattern;
		name = "invoke";
		if (element.TryGetCurrentPattern(InvokePattern.Pattern, out pattern)) return ((InvokePattern)pattern).Invoke;
		name = "toggle";
		if (element.TryGetCurrentPattern(TogglePattern.Pattern, out pattern)) return ((TogglePattern)pattern).Toggle;
		name = "select";
		if (element.TryGetCurrentPattern(SelectionItemPattern.Pattern, out pattern)) return ((SelectionItemPattern)pattern).Select;
		name = null;
		if (!element.TryGetCurrentPattern(ExpandCollapsePattern.Pattern, out pattern)) return null;
		var expand = (ExpandCollapsePattern)pattern;
		if (expand.Current.ExpandCollapseState == ExpandCollapseState.Expanded) {
			name = "collapse";
			return expand.Collapse;
		}
		name = "expand";
		return expand.Expand;
	}

	// Perform runs the pattern on its own thread: Invoke on a button that
	// opens a modal dialog may not return until the dialog closes, which
	// is reported as returned=false, not as a failure.
	static string Perform(string name, Action run, int waitMs) {
		Exception failure = null;
		var thread = new Thread(() => {
			try { run(); } catch (Exception e) { failure = e; }
		});
		thread.IsBackground = true;
		thread.SetApartmentState(ApartmentState.MTA);
		thread.Start();
		var returned = thread.Join(waitMs);
		if (failure != null) throw failure;
		return "{\"method\":" + Quote(name) + ",\"returned\":" + (returned ? "true" : "false") + ",\"screen\":" + Screen() + "}";
	}

	// HitsElement: the deepest element at point is the element or inside it.
	static bool HitsElement(AutomationElement element, Point point) {
		try {
			var walker = TreeWalker.ControlViewWalker;
			for (var hit = AutomationElement.FromPoint(point); hit != null; hit = walker.GetParent(hit)) {
				if (Automation.Compare(hit, element)) return true;
			}
		} catch (Exception) { }
		return false;
	}

	static string PointOf(AutomationElement element) {
		Point point;
		if (!element.TryGetClickablePoint(out point)) {
			// No clickable point: use the middle of the part on screen, and
			// only if that spot really belongs to the element, so a click
			// never lands on a window covering it.
			var r = element.Current.BoundingRectangle;
			var visible = r.IsEmpty ? r : Rect.Intersect(r, new Rect(0, 0, GetSystemMetrics(0), GetSystemMetrics(1)));
			if (visible.IsEmpty) throw new InvalidOperationException("the element has no position on screen");
			point = new Point(visible.X + visible.Width / 2, visible.Y + visible.Height / 2);
			if (!HitsElement(element, point)) throw new InvalidOperationException("the element is covered by another window; bring its window forward first");
		}
		return "{\"method\":\"point\",\"point\":[" + Num(point.X) + "," + Num(point.Y) + "],\"screen\":" + Screen() + "}";
	}
}
'@

function Initialize-Ui {
	if ($script:uiReady) { return }
	Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes, WindowsBase
	Add-Type -TypeDefinition $uiSource -ReferencedAssemblies UIAutomationClient, UIAutomationTypes, WindowsBase
	[BoxUi]::Init()
	$script:uiReady = $true
}

# ---- OCR: Windows.Media.Ocr on a PNG the host saved. The host sends its
# own screendump, so word boxes are screenshot pixels, and OCR reads what
# the screen shows even on a secure desktop this session cannot see. ----
function Initialize-Ocr {
	if ($script:ocrReady) { return }
	Add-Type -AssemblyName System.Runtime.WindowsRuntime
	$null = [Windows.Storage.StorageFile, Windows.Storage, ContentType = WindowsRuntime]
	$null = [Windows.Storage.Streams.RandomAccessStream, Windows.Storage.Streams, ContentType = WindowsRuntime]
	$null = [Windows.Media.Ocr.OcrEngine, Windows.Foundation, ContentType = WindowsRuntime]
	$null = [Windows.Graphics.Imaging.SoftwareBitmap, Windows.Foundation, ContentType = WindowsRuntime]
	$null = [Windows.Graphics.Imaging.BitmapDecoder, Windows.Graphics, ContentType = WindowsRuntime]
	$script:asTask = [System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object {
		$_.Name -eq 'AsTask' -and $_.GetParameters().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation`1'
	} | Select-Object -First 1
	$script:ocrReady = $true
}

function Wait-Async($operation, [Type]$type) {
	$task = $script:asTask.MakeGenericMethod($type).Invoke($null, @($operation))
	if (-not $task.Wait(20000)) { throw 'OCR did not finish in 20s' }
	$task.Result
}

function Get-OcrJson($request) {
	Initialize-Ocr
	$engine = [Windows.Media.Ocr.OcrEngine]::TryCreateFromUserProfileLanguages()
	if ($null -eq $engine) { throw 'no OCR language is installed for this user (add a language''s optical character recognition feature)' }
	$scale = if ($request.scale) { [int]$request.scale } else { 2 }
	$file = Wait-Async ([Windows.Storage.StorageFile]::GetFileFromPathAsync($request.path)) ([Windows.Storage.StorageFile])
	$stream = Wait-Async ($file.OpenAsync([Windows.Storage.FileAccessMode]::Read)) ([Windows.Storage.Streams.IRandomAccessStream])
	try {
		$decoder = Wait-Async ([Windows.Graphics.Imaging.BitmapDecoder]::CreateAsync($stream)) ([Windows.Graphics.Imaging.BitmapDecoder])
		# Small UI text reads far better scaled up; boxes are scaled back.
		$transform = [Windows.Graphics.Imaging.BitmapTransform]::new()
		$transform.ScaledWidth = $decoder.PixelWidth * $scale
		$transform.ScaledHeight = $decoder.PixelHeight * $scale
		$transform.InterpolationMode = [Windows.Graphics.Imaging.BitmapInterpolationMode]::Fant
		$bitmap = Wait-Async ($decoder.GetSoftwareBitmapAsync([Windows.Graphics.Imaging.BitmapPixelFormat]::Bgra8,
				[Windows.Graphics.Imaging.BitmapAlphaMode]::Premultiplied, $transform,
				[Windows.Graphics.Imaging.ExifOrientationMode]::IgnoreExifOrientation,
				[Windows.Graphics.Imaging.ColorManagementMode]::DoNotColorManage)) ([Windows.Graphics.Imaging.SoftwareBitmap])
		$result = Wait-Async ($engine.RecognizeAsync($bitmap)) ([Windows.Media.Ocr.OcrResult])
	} finally {
		$stream.Dispose()
	}
	$lines = foreach ($line in $result.Lines) {
		$words = foreach ($word in $line.Words) {
			$r = $word.BoundingRect
			[pscustomobject]@{ t = $word.Text; b = @([math]::Round($r.X / $scale, 1), [math]::Round($r.Y / $scale, 1), [math]::Round($r.Width / $scale, 1), [math]::Round($r.Height / $scale, 1)) }
		}
		[pscustomobject]@{ t = $line.Text; w = @($words) }
	}
	[pscustomobject]@{
		width = $decoder.PixelWidth; height = $decoder.PixelHeight
		language = $engine.RecognizerLanguage.LanguageTag; lines = @($lines)
	} | ConvertTo-Json -Depth 6 -Compress
}

function Set-DesktopClipboard($text) {
	if ($text -ne '') {
		Set-Clipboard -Value $text
		return
	}
	Add-Type -AssemblyName System.Windows.Forms
	[Windows.Forms.Clipboard]::Clear()
}

function Invoke-Op($request) {
	if ($request.op -eq 'tree') {
		Initialize-Ui
		return [BoxUi]::Snapshot([string]$request.scope, [string]$request.window, [int]$request.depth, [int]$request.max, [bool]$request.all, [int]$request.budgetMs)
	}
	if ($request.op -eq 'act') {
		Initialize-Ui
		return [BoxUi]::Act([long]$request.snapshot, [int]$request.index, [string]$request.action, [int]$request.waitMs)
	}
	if ($request.op -eq 'ocr') {
		try { return Get-OcrJson $request }
		finally { Remove-Item -Force -ErrorAction SilentlyContinue -LiteralPath $request.path }
	}
	if ($request.op -eq 'clipboard-set') {
		Set-DesktopClipboard ([string]$request.text)
		return '{}'
	}
	throw "unknown op '$($request.op)'"
}

function Send-Reply($id, $json) {
	[IO.File]::WriteAllText("$dir\$id.reply.tmp", $json, (New-Object Text.UTF8Encoding $false))
	Move-Item -Force -LiteralPath "$dir\$id.reply.tmp" -Destination "$dir\$id.reply"
}

function Start-Op($file) {
	$id = $file.BaseName
	try {
		$raw = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String((Get-Content -Raw $file.FullName).Trim()))
		$result = Invoke-Op ($raw | ConvertFrom-Json)
		Send-Reply $id ('{"ok":true,"result":' + $result + '}')
	} catch {
		$failure = $_.Exception
		while ($failure.InnerException) { $failure = $failure.InnerException }
		Send-Reply $id ('{"ok":false,"error":' + (ConvertTo-Json ([string]$failure.Message)) + '}')
	}
}

while ($true) {
	foreach ($file in Get-ChildItem -Path $dir -Filter '*.json' -ErrorAction SilentlyContinue) {
		try { Start-Request $file }
		catch { Set-Content -Encoding ascii -Path "$dir\$($file.BaseName).error" -Value $_.Exception.Message }
		Remove-Item -Force $file.FullName
	}
	foreach ($file in Get-ChildItem -Path $dir -Filter '*.req' -ErrorAction SilentlyContinue) {
		Start-Op $file
		Remove-Item -Force $file.FullName
	}
	Start-Sleep -Milliseconds 100
}
