"""cloud-init's own Ec2 datasource, told that it runs on EC2.

cloud-init requests IMDSv2 tokens only where the hardware UUID says "ec2", and
ignores that UUID in a container. Without this, an instance that requires
tokens would boot with no user data and no SSH key. Naming the platform makes
cloud-init behave as it does on EC2: it always uses a token, and it stops at
once when the metadata service is disabled.
"""

from cloudinit import sources
from cloudinit.sources import DataSourceEc2


class DataSourceNephos(DataSourceEc2.DataSourceEc2):
    def _get_cloud_name(self):
        return DataSourceEc2.CloudNames.AWS

    def check_instance_id(self, sys_cfg):
        """Trust the identity cached on the root filesystem.

        A root belongs to one instance for life. Without this, cloud-init asks
        the metadata service again on every boot, and a boot that finds it
        closed, because the appliance is stopping, would make a "new" instance:
        other SSH host keys, and per-instance modules run again. An AMI created
        from an instance (M12) must not contain /var/lib/cloud/instance.
        """
        return True


def get_datasource_list(depends):
    needs = (sources.DEP_FILESYSTEM, sources.DEP_NETWORK)
    return sources.list_from_depends(depends, [(DataSourceNephos, needs)])
