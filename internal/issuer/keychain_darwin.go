//go:build darwin && cgo

package issuer

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <Security/Security.h>
#include <CoreFoundation/CoreFoundation.h>
#include <string.h>

// The file-based macOS Keychain supports a per-item confirmation ACL for
// local CLI tools. Never pass NULL as the trusted application list.
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
static OSStatus issuerItem(int action, unsigned char *buf, unsigned char *pub) {
    SecKeychainRef kc = NULL;
    SecAccessRef acl = NULL;
    CFTypeRef result = NULL;
    CFDataRef value = NULL, meta = NULL;
    CFArrayRef list = NULL;
    CFMutableDictionaryRef q = NULL;
    OSStatus rc = SecKeychainCopyDomainDefault(kSecPreferencesDomainUser, &kc);
    if (rc != errSecSuccess) return rc;
    if (!kc) return errSecNotAvailable;
    rc = errSecAllocate;
    q = CFDictionaryCreateMutable(NULL,0,&kCFTypeDictionaryKeyCallBacks,&kCFTypeDictionaryValueCallBacks);
    if (!q) goto done;
    CFDictionarySetValue(q,kSecClass,kSecClassGenericPassword);
    CFDictionarySetValue(q,kSecAttrService,CFSTR("dev.tessora.issuer.0.6.2"));
    CFDictionarySetValue(q,kSecAttrAccount,CFSTR("issuer-01"));
    if (action == 1) {
        CFStringRef label = CFSTR("Tessora Internal Release Issuer 01 (0.6.2)");
        list = CFArrayCreate(NULL,NULL,0,&kCFTypeArrayCallBacks);
        if (!list) goto done;
        rc = SecAccessCreate(label,list,&acl);
        if (rc != errSecSuccess) goto done;
        rc = errSecAllocate;
        if (!acl) goto done;
        value = CFDataCreateWithBytesNoCopy(NULL,buf,32,kCFAllocatorNull);
        meta = CFDataCreate(NULL,pub,32);
        if (!value || !meta) goto done;
        CFDictionarySetValue(q,kSecUseKeychain,kc);
        CFDictionarySetValue(q,kSecAttrLabel,label);
        CFDictionarySetValue(q,kSecAttrAccess,acl);
        CFDictionarySetValue(q,kSecAttrGeneric,meta);
        CFDictionarySetValue(q,kSecValueData,value);
        rc = SecItemAdd(q,NULL);
    } else {
        const void *scope[] = {kc};
        list = CFArrayCreate(NULL,scope,1,&kCFTypeArrayCallBacks);
        if (!list) goto done;
        CFDictionarySetValue(q,kSecMatchSearchList,list);
        CFDictionarySetValue(q,kSecMatchLimit,kSecMatchLimitOne);
        CFDictionarySetValue(q,action==2 ? kSecReturnAttributes : kSecReturnData,kCFBooleanTrue);
        rc = SecItemCopyMatching(q,&result);
        if (rc != errSecSuccess) goto done;
        rc = errSecDecode;
        CFTypeRef data = result;
        if (action==2) {
            if (!result || CFGetTypeID(result)!=CFDictionaryGetTypeID()) goto done;
            data = CFDictionaryGetValue((CFDictionaryRef)result,kSecAttrGeneric);
        }
        if (!data || CFGetTypeID(data)!=CFDataGetTypeID() || CFDataGetLength((CFDataRef)data)!=32) goto done;
        memcpy(buf,CFDataGetBytePtr((CFDataRef)data),32);
        rc = errSecSuccess;
    }
done:
    if (result) CFRelease(result);
    if (q) CFRelease(q);
    if (value) CFRelease(value);
    if (meta) CFRelease(meta);
    if (acl) CFRelease(acl);
    if (list) CFRelease(list);
    CFRelease(kc);
    return rc;
}
#pragma clang diagnostic pop
*/
import "C"

import "fmt"

func keychainItem(op int, data, pub *[32]byte) error {
	var meta *C.uchar
	if pub != nil {
		meta = (*C.uchar)(&pub[0])
	}
	if status := C.issuerItem(C.int(op), (*C.uchar)(&data[0]), meta); status != 0 {
		return fmt.Errorf("keychain_status_%d", int(status))
	}
	return nil
}
