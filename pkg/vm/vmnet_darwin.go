package vm

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation -framework Virtualization -framework vmnet

#import <Foundation/Foundation.h>
#import <Virtualization/Virtualization.h>
#import <vmnet/vmnet.h>
#import <objc/message.h>

static void *voyager_start_vmnet_subnet(
	const char *gateway_ip,
	const char *start_ip,
	const char *end_ip,
	const char *mask_ip,
	int *out_status
) {
	@autoreleasepool {
		xpc_object_t desc = xpc_dictionary_create(NULL, NULL, 0);
		xpc_dictionary_set_uint64(desc, vmnet_operation_mode_key, VMNET_SHARED_MODE);
		if (gateway_ip && gateway_ip[0]) {
			xpc_dictionary_set_string(desc, vmnet_start_address_key, start_ip);
			xpc_dictionary_set_string(desc, vmnet_end_address_key, end_ip);
			xpc_dictionary_set_string(desc, vmnet_subnet_mask_key, mask_ip);
		}

		__block interface_ref iface = NULL;
		__block vmnet_return_t status = VMNET_FAILURE;
		dispatch_semaphore_t sem = dispatch_semaphore_create(0);
		dispatch_queue_t q = dispatch_queue_create("voyager.vmnet", DISPATCH_QUEUE_SERIAL);

		iface = vmnet_start_interface(desc, q, ^(vmnet_return_t s, xpc_object_t param) {
			status = s;
			dispatch_semaphore_signal(sem);
		});
		dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 10 * NSEC_PER_SEC));
		xpc_release(desc);

		if (out_status) {
			*out_status = (int)status;
		}
		if (status != VMNET_SUCCESS || iface == NULL) {
			return NULL;
		}
		return (void *)iface;
	}
}

static void voyager_stop_vmnet_subnet(void *ref) {
	if (!ref) return;
	@autoreleasepool {
		interface_ref iface = (interface_ref)ref;
		dispatch_semaphore_t sem = dispatch_semaphore_create(0);
		dispatch_queue_t q = dispatch_queue_create("voyager.vmnet.stop", DISPATCH_QUEUE_SERIAL);
		vmnet_stop_interface(iface, q, ^(vmnet_return_t s) {
			dispatch_semaphore_signal(sem);
		});
		dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 5 * NSEC_PER_SEC));
	}
}

static int voyager_attach_vmnet_to_netdev(void *netdev_ptr, void *iface_ref) {
	@autoreleasepool {
		VZVirtioNetworkDeviceConfiguration *netCfg = (__bridge VZVirtioNetworkDeviceConfiguration *)netdev_ptr;
		Class cls = NSClassFromString(@"_VZVmnetNetworkDeviceAttachment");
		if (!cls) {
			cls = NSClassFromString(@"VZVmnetNetworkDeviceAttachment");
		}
		if (!cls) {
			return -1;
		}
		SEL sel = NSSelectorFromString(@"initWithNetwork:");
		if (![cls instancesRespondToSelector:sel]) {
			return -2;
		}
		id allocObj = [cls alloc];
		id attachment = ((id (*)(id, SEL, void *))objc_msgSend)(allocObj, sel, iface_ref);
		if (!attachment) {
			return -3;
		}
		[netCfg setAttachment:attachment];
		return 0;
	}
}
*/
import "C"

import (
	"fmt"
	"net"
	"reflect"
	"unsafe"

	"github.com/Code-Hex/vz/v3"
)

func objcPtr(v any) unsafe.Pointer {
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Ptr || rv.Kind() == reflect.Interface {
		rv = rv.Elem()
	}
	if rv.Kind() == reflect.Struct {
		if f := rv.FieldByName("pointer"); f.IsValid() {
			if p := f.FieldByName("ptr"); p.IsValid() {
				return unsafe.Pointer(p.Pointer())
			}
		}
	}
	return nil
}

// NetworkRuntime keeps any active vmnet interface_ref alive for the lifetime
// of the guest process.
type NetworkRuntime struct {
	ifaces []unsafe.Pointer
}

func (r *NetworkRuntime) Close() {
	if r == nil {
		return
	}
	for _, ref := range r.ifaces {
		C.voyager_stop_vmnet_subnet(ref)
	}
	r.ifaces = nil
}

// attachVmnetSubnet starts a dedicated macOS vmnet shared L2 bridge (e.g.
// bridge101, bridge102) on the requested /24 subnet and attaches it to netCfg.
func attachVmnetSubnet(netCfg *vz.VirtioNetworkDeviceConfiguration, subnet string, rt *NetworkRuntime) error {
	ip, ipnet, err := net.ParseCIDR(subnet)
	if err != nil || ip.To4() == nil {
		return fmt.Errorf("invalid IPv4 subnet %q", subnet)
	}
	v4 := ipnet.IP.To4()
	gw := fmt.Sprintf("%d.%d.%d.1", v4[0], v4[1], v4[2])
	endIP := fmt.Sprintf("%d.%d.%d.254", v4[0], v4[1], v4[2])

	cGw := C.CString(gw)
	defer C.free(unsafe.Pointer(cGw))
	cStart := C.CString(gw)
	defer C.free(unsafe.Pointer(cStart))
	cEnd := C.CString(endIP)
	defer C.free(unsafe.Pointer(cEnd))
	cMask := C.CString("255.255.255.0")
	defer C.free(unsafe.Pointer(cMask))

	var status C.int
	ref := C.voyager_start_vmnet_subnet(cGw, cStart, cEnd, cMask, &status)
	if ref == nil {
		return fmt.Errorf("vmnet_start_interface(%s) failed with status %d", subnet, int(status))
	}
	rc := C.voyager_attach_vmnet_to_netdev(objcPtr(netCfg), ref)
	if rc != 0 {
		C.voyager_stop_vmnet_subnet(ref)
		return fmt.Errorf("attach VZVmnetNetworkDeviceAttachment failed (rc=%d)", int(rc))
	}
	if rt != nil {
		rt.ifaces = append(rt.ifaces, ref)
	}
	return nil
}
