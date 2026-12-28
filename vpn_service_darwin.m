//go:build darwin && cgo

#import <ServiceManagement/ServiceManagement.h>
#import <AppKit/AppKit.h>

int spVPNService(int install) {
    @autoreleasepool {
        if (@available(macOS 13.0, *)) {
            SMAppService *service = [SMAppService daemonServiceWithPlistName:@"studio.mario.smartproxy.vpn.plist"];
            if (install && (service.status == SMAppServiceStatusNotRegistered ||
                            service.status == SMAppServiceStatusNotFound)) {
                NSError *error = nil;
                if (![service registerAndReturnError:&error] && service.status != SMAppServiceStatusRequiresApproval) {
                    NSLog(@"SmartProxy VPN registration: %@", error);
                    return -1;
                }
                if (service.status == SMAppServiceStatusRequiresApproval) {
                    dispatch_async(dispatch_get_main_queue(), ^{
                        if (service.status != SMAppServiceStatusRequiresApproval) return;
                        NSAlert *guide = [[NSAlert alloc] init];
                        guide.messageText = @"Allow SmartProxy to run in the background";
                        guide.informativeText = @"In System Settings, enable SmartProxy under Login Items → Allow in the Background. This lets SmartProxy manage the VPN proxy when you reconnect. Your routes and DNS stay unchanged.";
                        [guide addButtonWithTitle:@"Open Login Items"];
                        [guide addButtonWithTitle:@"Later"];
                        if ([guide runModal] == NSAlertFirstButtonReturn) {
                            [SMAppService openSystemSettingsLoginItems];
                        }
                        [guide release];
                    });
                }
            }
            return (int)service.status;
        }
        return -1;
    }
}
