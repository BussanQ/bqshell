#import <Cocoa/Cocoa.h>
#import <Security/Security.h>
#import <WebKit/WebKit.h>
#import "_cgo_export.h"

@interface BQWindow : NSObject <NSApplicationDelegate,NSWindowDelegate,WKNavigationDelegate,WKScriptMessageHandler,WKURLSchemeHandler>
@property NSWindow *window;
@property WKWebView *view;
@property NSStatusItem *status;
@property BOOL ready;
@property BOOL hideOnClose;
@property BOOL stopping;
@end

static BQWindow *host;
static NSString *const origin = @"bqshell://app/";

static void sendString(NSString *s) {
    if (!host.view || host.stopping) return;
    // Arguments are passed as data. Terminal output never becomes JS source.
    [host.view callAsyncJavaScript:@"window.__bqReceive(JSON.parse(payload))"
                        arguments:@{@"payload":s} inFrame:nil
                    inContentWorld:WKContentWorld.pageWorld completionHandler:nil];
}

static void event(NSString *name, id data) {
    NSData *d=[NSJSONSerialization dataWithJSONObject:@{@"event":name,@"data":data} options:0 error:nil];
    sendString([[NSString alloc] initWithData:d encoding:NSUTF8StringEncoding]);
}

void bqEmit(const void *line, size_t length) {
    @autoreleasepool {
        NSString *s = [[NSString alloc] initWithBytes:line length:length encoding:NSUTF8StringEncoding];
        dispatch_async(dispatch_get_main_queue(), ^{sendString(s);});
    }
}

@interface BQWebView : WKWebView
@end

@implementation BQWebView
- (BOOL)performDragOperation:(id<NSDraggingInfo>)sender {
    NSArray<NSURL *> *urls = [sender.draggingPasteboard readObjectsForClasses:@[NSURL.class]
        options:@{NSPasteboardURLReadingFileURLsOnlyKey:@YES}];
    if (urls.count) {
        NSPoint p = [self convertPoint:sender.draggingLocation fromView:nil];
        event(@"drop",@{@"paths":[urls valueForKey:@"path"],@"x":@(p.x),@"y":@(self.isFlipped?p.y:self.bounds.size.height-p.y)});
        return YES;
    }
    return [super performDragOperation:sender];
}
@end

@implementation BQWindow
- (void)webView:(WKWebView *)webView startURLSchemeTask:(id<WKURLSchemeTask>)task {
    NSURL *url=task.request.URL;
    NSString *path = url.path.length > 1 ? [url.path substringFromIndex:1] : @"index.html";
    int length=0;
    void *buffer=[url.host isEqual:@"app"]?bqAsset((char*)path.UTF8String,&length):NULL;
    if(!buffer){
        [task didFailWithError:[NSError errorWithDomain:NSURLErrorDomain code:NSURLErrorFileDoesNotExist userInfo:nil]];
        return;
    }
    NSData *data=[NSData dataWithBytesNoCopy:buffer length:length freeWhenDone:YES];
    NSDictionary *mimes=@{@"html":@"text/html",@"css":@"text/css",@"js":@"application/javascript",
      @"svg":@"image/svg+xml",@"woff2":@"font/woff2",@"png":@"image/png"};
    NSString *mime=mimes[path.pathExtension]?:@"application/octet-stream";
    NSURLResponse *response=[[NSURLResponse alloc] initWithURL:url MIMEType:mime expectedContentLength:length textEncodingName:@"utf-8"];
    [task didReceiveResponse:response];
    [task didReceiveData:data];
    [task didFinish];
}
- (void)webView:(WKWebView *)webView stopURLSchemeTask:(id<WKURLSchemeTask>)task {}
- (void)webView:(WKWebView *)webView decidePolicyForNavigationAction:(WKNavigationAction *)action decisionHandler:(void (^)(WKNavigationActionPolicy))decision {
    NSURL *url=action.request.URL;
    BOOL allowed=action.targetFrame.isMainFrame && [url.absoluteString isEqual:origin] && !self.ready;
    decision(allowed?WKNavigationActionPolicyAllow:WKNavigationActionPolicyCancel);
}
- (void)userContentController:(WKUserContentController *)c didReceiveScriptMessage:(WKScriptMessage *)m {
    if (!m.frameInfo.isMainFrame || ![m.frameInfo.request.URL.absoluteString isEqual:origin] ||
        ![m.body isKindOfClass:NSString.class]) return;
    bqRequest((char*)[(NSString*)m.body UTF8String]);
}
- (void)webViewWebContentProcessDidTerminate:(WKWebView *)view {
    self.ready=NO;
    NSAlert *a=[NSAlert new];
    a.messageText=@"窗口进程已意外退出";
    a.informativeText=@"现有会话将关闭，请重新打开 BQShell。";
    [a runModal];
    [self stop];
}
- (void)action:(NSMenuItem*)sender {
    event(@"menu",sender.representedObject);
}
- (void)add:(NSMenu*)menu title:(NSString*)title key:(NSString*)key action:(NSString*)name {
    NSMenuItem *item = [menu addItemWithTitle:title action:@selector(action:) keyEquivalent:key];
    item.target=self;
    item.representedObject=name;
}
- (NSMenu*)group:(NSString*)name {
    NSMenu *menu=[[NSMenu alloc]initWithTitle:name];
    [NSApp.mainMenu addItemWithTitle:name action:nil keyEquivalent:@""].submenu=menu;
    return menu;
}
- (void)shortcuts:(NSDictionary*)values {
    for (NSMenuItem *group in NSApp.mainMenu.itemArray) {
        for (NSMenuItem *item in group.submenu.itemArray) {
            if (item.target != self || !item.representedObject) continue;
            NSString *shortcut = values[item.representedObject];
            if (![shortcut isKindOfClass:NSString.class]) continue;
            NSArray<NSString *> *parts = [shortcut componentsSeparatedByString:@"+"];
            NSString *key = parts.lastObject;
            if ([key isEqual:@"Enter"]) key = @"\r";
            NSEventModifierFlags flags = 0;
            if ([parts containsObject:@"Meta"]) flags |= NSEventModifierFlagCommand;
            if ([parts containsObject:@"Control"]) flags |= NSEventModifierFlagControl;
            if ([parts containsObject:@"Shift"]) flags |= NSEventModifierFlagShift;
            if ([parts containsObject:@"Alt"]) flags |= NSEventModifierFlagOption;
            // Non-printing keys are handled by the WebView keydown listener.
            item.keyEquivalent = key.length == 1 && flags != 0 ? key : @"";
            item.keyEquivalentModifierMask = flags;
        }
    }
}
- (void)menus {
    NSApp.mainMenu=[NSMenu new];
    NSMenu *app=[self group:@"BQShell"];
    [self add:app title:@"关于 BQShell" key:@"" action:@"about"];
    [self add:app title:@"设置…" key:@"," action:@"settings"];
    [app addItem:NSMenuItem.separatorItem];
    [app addItemWithTitle:@"隐藏 BQShell" action:@selector(hide:) keyEquivalent:@"h"];
    [app addItemWithTitle:@"退出 BQShell" action:@selector(terminate:) keyEquivalent:@"q"];
    NSMenu *file=[self group:@"会话"];
    [self add:file title:@"新建标签页" key:@"t" action:@"tab"];
    [self add:file title:@"本地终端" key:@"l" action:@"local"];
    [self add:file title:@"新建连接…" key:@"n" action:@"new"];
    [self add:file title:@"连接管理器" key:@"o" action:@"manager"];
    [self add:file title:@"重新连接" key:@"r" action:@"reconnect"];
    [self add:file title:@"导入与导出…" key:@"" action:@"import"];
    [file addItem:NSMenuItem.separatorItem];
    [self add:file title:@"关闭标签页" key:@"w" action:@"close"];
    NSMenu *edit=[self group:@"编辑"];
    [edit addItemWithTitle:@"撤销" action:@selector(undo:) keyEquivalent:@"z"];
    [edit addItemWithTitle:@"重做" action:@selector(redo:) keyEquivalent:@"Z"];
    [edit addItem:NSMenuItem.separatorItem];
    [edit addItemWithTitle:@"剪切" action:@selector(cut:) keyEquivalent:@"x"];
    [edit addItemWithTitle:@"拷贝" action:@selector(copy:) keyEquivalent:@"c"];
    [edit addItemWithTitle:@"粘贴" action:@selector(paste:) keyEquivalent:@"v"];
    [edit addItemWithTitle:@"全选" action:@selector(selectAll:) keyEquivalent:@"a"];
    [self add:edit title:@"查找…" key:@"f" action:@"find"];
    NSMenu *view=[self group:@"显示"];
    [self add:view title:@"切换侧边栏" key:@"b" action:@"side"];
    [self add:view title:@"切换底栏" key:@"j" action:@"bottom"];
    [self add:view title:@"快捷命令" key:@"k" action:@"commands"];
    [self add:view title:@"上一个标签页" key:@"[" action:@"prev"];
    [self add:view title:@"下一个标签页" key:@"]" action:@"next"];
    [self add:view title:@"终端全屏" key:@"\r" action:@"zoom"];
    NSMenu *window=[self group:@"窗口"];
    [window addItemWithTitle:@"最小化" action:@selector(performMiniaturize:) keyEquivalent:@"m"];
    [window addItemWithTitle:@"缩放" action:@selector(performZoom:) keyEquivalent:@""];
    NSApp.windowsMenu=window;
    [self add:[self group:@"帮助"] title:@"使用帮助" key:@"?" action:@"about"];
}
- (void)applicationDidFinishLaunching:(NSNotification*)notification {
    [self menus];
    NSRect rect=NSMakeRect(0,0,1260,806);
    NSRect area=NSScreen.mainScreen.visibleFrame;
    rect.size.width=MIN(rect.size.width,area.size.width-24);
    rect.size.height=MIN(rect.size.height,area.size.height-24);
    self.window=[[NSWindow alloc] initWithContentRect:rect styleMask:NSWindowStyleMaskTitled|NSWindowStyleMaskClosable|NSWindowStyleMaskMiniaturizable|NSWindowStyleMaskResizable backing:NSBackingStoreBuffered defer:NO];
    self.window.releasedWhenClosed=NO;
    self.window.delegate=self;
    self.window.title=@"BQShell";
    self.window.contentMinSize=NSMakeSize(840,560);
    [self.window center];
    [self.window setFrameAutosaveName:@"BQShell.Main"];
    WKWebViewConfiguration *config=[WKWebViewConfiguration new];
    config.websiteDataStore=WKWebsiteDataStore.nonPersistentDataStore;
    [config setURLSchemeHandler:self forURLScheme:@"bqshell"];
    [config.userContentController addScriptMessageHandler:self name:@"bq"];
    self.view=[[BQWebView alloc]initWithFrame:rect configuration:config];
    self.view.navigationDelegate=self;
    self.view.allowsBackForwardNavigationGestures=NO;
    [self.view registerForDraggedTypes:@[NSPasteboardTypeFileURL]];
    self.window.contentView=self.view;
    [self.window makeKeyAndOrderFront:nil];
    [NSApp activateIgnoringOtherApps:YES];
    [self.view loadRequest:[NSURLRequest requestWithURL:[NSURL URLWithString:origin]]];
}
- (void)restore:(id)sender {
    [NSApp activateIgnoringOtherApps:YES];
    [self.window makeKeyAndOrderFront:nil];
}
- (BOOL)applicationShouldHandleReopen:(NSApplication *)app hasVisibleWindows:(BOOL)visible{
    [self restore:nil];return YES;
}
- (void)setTray:(BOOL)tray {
    self.hideOnClose=tray;
    if (tray && !self.status) {
        self.status=[NSStatusBar.systemStatusBar statusItemWithLength:NSSquareStatusItemLength];
        self.status.button.image=[NSImage imageWithSystemSymbolName:@"terminal" accessibilityDescription:@"显示 BQShell"];
        self.status.button.target=self;
        self.status.button.action=@selector(restore:);
    }else if(!tray && self.status){
        [NSStatusBar.systemStatusBar removeStatusItem:self.status]; self.status=nil;
    }
}
- (void)stop {
    if(self.stopping)return;
    self.stopping=YES;
    [self.window orderOut:nil];
    [NSApp stop:nil];
    [NSApp postEvent:[NSEvent otherEventWithType:NSEventTypeApplicationDefined location:NSZeroPoint modifierFlags:0 timestamp:0 windowNumber:0 context:nil subtype:0 data1:0 data2:0] atStart:NO];
}
- (BOOL)windowShouldClose:(NSWindow*)w {
    if(self.hideOnClose){[w orderOut:nil];return NO;}
    if(!self.ready)[self stop]; else event(@"quit",@YES);
    return NO;
}
- (NSApplicationTerminateReply)applicationShouldTerminate:(NSApplication*)sender {
    if(!self.ready)[self stop];else{[self restore:nil];event(@"quit",@YES);}
    return NSTerminateCancel;
}
@end

void bqRun(void) {
    @autoreleasepool {
        NSApplication *a=[NSApplication sharedApplication];
        [a setActivationPolicy:NSApplicationActivationPolicyRegular];
        host=[BQWindow new]; a.delegate=host;
        [a run];
        [host.view.configuration.userContentController removeScriptMessageHandlerForName:@"bq"];
        host=nil;
    }
}

void bqAlert(const char *s) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        NSAlert *a=[NSAlert new];
        a.messageText=@"BQShell";
        a.informativeText=[NSString stringWithUTF8String:s];
        [a runModal];
    }
}

static id command(NSString *name,NSDictionary *p) {
    if([name isEqual:@"native.open"]){
        NSOpenPanel *panel=[NSOpenPanel openPanel];
        panel.canChooseDirectories=[p[@"directory"] boolValue];
        panel.canChooseFiles=![p[@"directory"] boolValue] || [p[@"files"] boolValue];
        panel.allowsMultipleSelection=[p[@"multiple"] boolValue];
        panel.showsHiddenFiles=[p[@"hidden"] boolValue];
        panel.treatsFilePackagesAsDirectories=NO;
        if(p[@"title"]) panel.title=p[@"title"];
        if(p[@"path"]) panel.directoryURL=[NSURL fileURLWithPath:p[@"path"] isDirectory:YES];
        if([panel runModal]==NSModalResponseOK)return [panel.URLs valueForKey:@"path"];
        return @[];
    }
    if([name isEqual:@"native.save"]){
        NSSavePanel *panel=[NSSavePanel savePanel];
        panel.canCreateDirectories=YES;
        panel.nameFieldStringValue=p[@"name"]?:@"";
        if(p[@"title"])panel.title=p[@"title"];
        if(p[@"path"])panel.directoryURL=[NSURL fileURLWithPath:p[@"path"] isDirectory:YES];
        return [panel runModal]==NSModalResponseOK?panel.URL.path:@"";
    }
    if([name isEqual:@"native.reveal"] && p[@"path"]){
        [NSWorkspace.sharedWorkspace activateFileViewerSelectingURLs:@[[NSURL fileURLWithPath:p[@"path"]]]];
    }else if([name isEqual:@"native.editor"]){
        NSWorkspace *ws=NSWorkspace.sharedWorkspace;
        NSString *file=p[@"path"];
        NSString *application=p[@"editor"];
        NSURL *editor=application.length ? [NSURL fileURLWithPath:application isDirectory:YES] : [ws URLForApplicationWithBundleIdentifier:@"com.apple.TextEdit"];
        if(!editor || ![editor.pathExtension.lowercaseString isEqual:@"app"] ||
           ![file.stringByDeletingLastPathComponent.lastPathComponent hasPrefix:@"BQShell-edit-"]) {
            @throw [NSException exceptionWithName:@"BQEditor" reason:@"请选择一个有效的 macOS 文本编辑器" userInfo:nil];
        }
        [ws openURLs:@[[NSURL fileURLWithPath:file]] withApplicationAtURL:editor
            configuration:[NSWorkspaceOpenConfiguration configuration]
            completionHandler:^(NSRunningApplication *app, NSError *error){
                if(error) dispatch_async(dispatch_get_main_queue(), ^{event(@"editor-error",error.localizedDescription);});
            }];
    }else if([name isEqual:@"native.copy"]){
        [NSPasteboard.generalPasteboard clearContents];
        [NSPasteboard.generalPasteboard setString:p[@"text"]?:@"" forType:NSPasteboardTypeString];
    }else if([name isEqual:@"native.paste"]){
        return [NSPasteboard.generalPasteboard stringForType:NSPasteboardTypeString]?:@"";
    }else if([name isEqual:@"native.fonts"]){
        return [NSFontManager.sharedFontManager.availableFontFamilies sortedArrayUsingSelector:@selector(localizedStandardCompare:)];
    }else if([name isEqual:@"native.appearance"]){
        NSString *theme=p[@"theme"];
        host.window.appearance=[theme isEqual:@"dark"]?[NSAppearance appearanceNamed:NSAppearanceNameDarkAqua]:
           ([theme isEqual:@"light"]?[NSAppearance appearanceNamed:NSAppearanceNameAqua]:nil);
        [host setTray:[p[@"tray"] boolValue]];
        [host shortcuts:p[@"shortcuts"]];
        host.ready=YES;
    }else if([name isEqual:@"native.title"]){
        host.window.title=p[@"title"]?:@"BQShell";
    }else if([name isEqual:@"native.quit"]){
        [host stop];
    }
    return NSNull.null;
}

char *bqNative(const char *method,const char *params) {
    @autoreleasepool {
        NSString *name=[NSString stringWithUTF8String:method];
        NSData *data=[NSData dataWithBytes:params length:strlen(params)];
        NSDictionary *p=[NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
        __block NSDictionary *res;
        dispatch_sync(dispatch_get_main_queue(), ^{
            @try {
                res=@{@"value":command(name,p)?:NSNull.null};
            }@catch(NSException *e){
                res=@{@"error":e.reason?:@"系统操作失败"};
            }
        });
        NSString *s=[[NSString alloc]initWithData:[NSJSONSerialization dataWithJSONObject:res options:0 error:nil] encoding:NSUTF8StringEncoding];
        return strdup(s.UTF8String);
    }
}

int bqVault(const char *op,const char *key,const char *password,char **out) {
    @autoreleasepool {
        NSMutableDictionary *q=[@{(__bridge id)kSecClass:(__bridge id)kSecClassGenericPassword,
            (__bridge id)kSecAttrService:@"app.bqshell.desktop",
            (__bridge id)kSecAttrAccount:[NSString stringWithUTF8String:key]} mutableCopy];
        if(!strcmp(op,"delete"))return SecItemDelete((__bridge CFDictionaryRef)q);
        if(!strcmp(op,"put")){
            q[(__bridge id)kSecValueData]=[NSData dataWithBytes:password length:strlen(password)];
            q[(__bridge id)kSecAttrAccessible]=(__bridge id)kSecAttrAccessibleWhenUnlockedThisDeviceOnly;
            return SecItemAdd((__bridge CFDictionaryRef)q,NULL);
        }
        q[(__bridge id)kSecReturnData]=@YES;
        q[(__bridge id)kSecMatchLimit]=(__bridge id)kSecMatchLimitOne;
        CFTypeRef value=NULL;
        OSStatus status=SecItemCopyMatching((__bridge CFDictionaryRef)q,&value);
        if(status==errSecSuccess){
            NSData *bytes=CFBridgingRelease(value);
            NSString *s=[[NSString alloc]initWithData:bytes encoding:NSUTF8StringEncoding];
            if(!s)return errSecDecode;
            *out=strdup(s.UTF8String);
        }
        return status;
    }
}
