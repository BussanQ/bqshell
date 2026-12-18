#import <Foundation/Foundation.h>
#import <Security/Security.h>

static OSStatus accessItem(NSString *op, NSString *key, NSData *password, NSData **result) {
    if (!key.length) return errSecParam;
    NSMutableDictionary *q = [@{
        (__bridge id)kSecClass: (__bridge id)kSecClassGenericPassword,
        (__bridge id)kSecAttrService: @"app.bqshell.desktop",
        (__bridge id)kSecAttrAccount: key
    } mutableCopy];
    if ([op isEqualToString:@"delete"]) return SecItemDelete((__bridge CFDictionaryRef)q);
    if ([op isEqualToString:@"put"] && password) {
        q[(__bridge id)kSecValueData] = password;
        q[(__bridge id)kSecAttrAccessible] = (__bridge id)kSecAttrAccessibleWhenUnlockedThisDeviceOnly;
        return SecItemAdd((__bridge CFDictionaryRef)q, NULL);
    }
    if (![op isEqualToString:@"get"]) return errSecParam;
    q[(__bridge id)kSecReturnData] = @YES;
    q[(__bridge id)kSecMatchLimit] = (__bridge id)kSecMatchLimitOne;
    CFTypeRef value = NULL;
    OSStatus status = SecItemCopyMatching((__bridge CFDictionaryRef)q, &value);
    *result = CFBridgingRelease(value);
    return status;
}

@protocol BQVault
- (void)checkConnection:(void (^)(void))reply;
- (void)perform:(NSString *)op key:(NSString *)key password:(NSData *)password
          reply:(void (^)(OSStatus, NSData *))reply;
@end

static NSString *requirement(NSString *identifier, NSString *fingerprint) {
    return [NSString stringWithFormat:@"identifier \"%@\" and certificate leaf = H\"%@\"",
            identifier, fingerprint];
}

#ifdef BQ_VAULT_SIGNER
// This target has no dependency on the Go binary, web assets or main app signature.
@interface BQVaultService : NSObject <NSXPCListenerDelegate, BQVault>
@end

@implementation BQVaultService
- (BOOL)listener:(NSXPCListener *)listener shouldAcceptNewConnection:(NSXPCConnection *)connection {
    [connection setCodeSigningRequirement:requirement(@"app.bqshell.desktop", @BQ_VAULT_SIGNER)];
    connection.exportedInterface = [NSXPCInterface interfaceWithProtocol:@protocol(BQVault)];
    connection.exportedObject = self;
    [connection resume];
    return YES;
}

- (void)checkConnection:(void (^)(void))reply { reply(); }

- (void)perform:(NSString *)op key:(NSString *)key password:(NSData *)password
          reply:(void (^)(OSStatus, NSData *))reply {
    NSData *result = nil;
    OSStatus status = accessItem(op, key, password, &result);
    reply(status, result);
}
@end

int main(void) {
    @autoreleasepool {
        // The listener holds its delegate weakly.
        __attribute__((objc_precise_lifetime)) BQVaultService *service = [BQVaultService new];
        NSXPCListener *listener = [NSXPCListener serviceListener];
        listener.delegate = service;
        [listener resume];
    }
    return 0;
}
#else
static OSStatus serviceAccess(NSString *signer, NSString *op, NSString *key,
                              NSData *password, NSData **result) {
    NSString *name = @"app.bqshell.desktop.vault";
    NSXPCConnection *connection = [[NSXPCConnection alloc] initWithServiceName:name];
    [connection setCodeSigningRequirement:requirement(name, signer)];
    connection.remoteObjectInterface = [NSXPCInterface interfaceWithProtocol:@protocol(BQVault)];
    [connection resume];

    __block OSStatus status = errSecNotAvailable;
    __block NSData *data = nil;
    id<BQVault> proxy = [connection synchronousRemoteObjectProxyWithErrorHandler:^(NSError *error) {
        status = errSecNotAvailable;
    }];
    // XPC verifies incoming messages. Require a verified reply before sending a secret.
    __block BOOL verified = NO;
    [proxy checkConnection:^{ verified = YES; }];
    if (verified) {
        [proxy perform:op key:key password:password reply:^(OSStatus code, NSData *value) {
            status = code;
            data = value;
        }];
    }
    [connection invalidate];
    *result = data;
    return status;
}

int bqVault(const char *op, const char *key, const char *password, char **out) {
    @autoreleasepool {
        NSString *signer = NSBundle.mainBundle.infoDictionary[@"BQVaultSigner"];
        NSString *action = [NSString stringWithUTF8String:op];
        NSString *account = [NSString stringWithUTF8String:key];
        NSData *secret = [NSData dataWithBytes:password length:strlen(password)];
        NSData *result = nil;
        OSStatus status = signer ? serviceAccess(signer, action, account, secret, &result)
                                 : accessItem(action, account, secret, &result);
        if (status == errSecSuccess && [action isEqualToString:@"get"]) {
            NSString *s = [[NSString alloc] initWithData:result encoding:NSUTF8StringEncoding];
            if (!s) return errSecDecode;
            *out = strdup(s.UTF8String);
            if (!*out) return errSecAllocate;
        }
        return status;
    }
}
#endif
